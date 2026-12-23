// Pure helpers that turn api shapes into what the charts draw.

import { bucketSeconds as bucketWidth } from "@/lib/gaps";
import { unvouchedKind, versionRange, type UnvouchedKind } from "@/lib/fidelity";
import { completenessOf, coverageOf, partialKinds, type PartialKind } from "@/lib/partial";
import { saturatingCastToBips, saturatingUMul, toUint64 } from "@/lib/pricer";
import type { BatchPoint, ConstraintSet, ConstraintSetEntry, PricerModel, Series, SeriesCompleteness, SeriesPoint, SeriesResolution } from "@/types";
import { formatDuration, formatGas, formatGasPerSecond, formatInteger, weiToEthNumber, weiToGweiNumber } from "./format";

export const MAX_SERIES = 6;

export function seriesColor(index: number): string {
  return `var(--series-${Math.min(MAX_SERIES, index + 1)})`;
}

/** Colour of the "unknown split" series: the muted ink, never a constraint colour. */
export const UNKNOWN_COLOR = "var(--ink-3)";

export const FLOOR_COLOR = "var(--floor)";

export const MARKER_COLOR = "var(--marker)";

export function contributionRampStep(exponentBips: number): number {
  const x = Math.max(0, exponentBips / 10_000);
  return 1 + Math.round(Math.min(1, x / 4) * 8);
}

export function constraintLabel(c: Pick<ConstraintSetEntry, "target" | "window">): string {
  return `${formatGasPerSecond(c.target)} over ${formatDuration(c.window)}`;
}

export function shortConstraintLabel(c: Pick<ConstraintSetEntry, "target" | "window">): string {
  return `${formatGasPerSecond(c.target)} · ${formatDuration(c.window)}`;
}

export function seriesResolutionLabel(resolution: SeriesResolution): string {
  const labels: Record<SeriesResolution, string> = {
    block: "one point per block",
    "1s": "1-second buckets",
    "5s": "5-second buckets",
    "1m": "1-minute buckets",
    "15m": "15-minute buckets",
    "1h": "1-hour buckets",
  };
  return labels[resolution];
}

export function bipsToXValue(bips: number): number {
  return bips / 10_000;
}

export function sharesOf(bips: readonly number[]): number[] {
  const total = bips.reduce((sum, b) => sum + Math.max(0, b), 0);
  return bips.map((b) => (total > 0 ? Math.max(0, b) / total : 0));
}

/**
 * One drawable series: constraint `index` of constraint set `setId`. Series
 * are keyed by set and index so a replaced constraint never joins its
 * successor across an owner action. Legacy networks (by the network's
 * `model`, never inferred from an empty set list) get a single pseudo segment
 * with set id 0 and no constraint definition.
 */
export type Segment = {
  key: `c${number}_${number}`;
  backlogKey: `b${number}_${number}`;
  backlogMaxKey: `bm${number}_${number}`;
  setId: number;
  index: number;
  label: string;
  color: string;
  constraint: ConstraintSetEntry | null;
};

export const UNKNOWN_KEY = "cUnknown";
export const UNKNOWN_LABEL = "unknown split (total x, constraint set unknown)";
/** The same series for points whose set is known but whose per-constraint split predates the record (a null `constraintBips`). */
export const NULL_SPLIT_LABEL = "unknown split (total x, split not recorded)";
/** Legend and tooltip label for the part of a bucket whose destination is not recorded. */
export const UNSPLIT_FEES_LABEL = "destination unavailable";

export function unknownBacklogKey(index: number): `bu${number}` {
  return `bu${index}`;
}

export function unknownBacklogMaxKey(index: number): `bmu${number}` {
  return `bmu${index}`;
}

export function unknownSlotLabel(index: number): string {
  return `C${index + 1} · definition unknown`;
}

export function contributionKey(setId: number, index: number): `c${number}_${number}` {
  return `c${setId}_${index}`;
}

export function backlogKey(setId: number, index: number): `b${number}_${number}` {
  return `b${setId}_${index}`;
}

export function backlogMaxKey(setId: number, index: number): `bm${number}_${number}` {
  return `bm${setId}_${index}`;
}

export function targetKey(index: number): `tgt${number}` {
  return `tgt${index}`;
}

/** Short name of a set for legends and tooltips: "set 6 (from block 53,578,754)". */
export function setLabel(set: Pick<ConstraintSet, "id" | "effectiveBlock">): string {
  return `set ${set.id} (from block ${set.effectiveBlock.toLocaleString("en-US")})`;
}

export function segmentLabel(set: Pick<ConstraintSet, "id" | "effectiveBlock">, index: number, c: Pick<ConstraintSetEntry, "target" | "window">): string {
  return `C${index + 1} · ${shortConstraintLabel(c)} · ${setLabel(set)}`;
}

export function sortedSets(series: Pick<Series, "constraintSets">): ConstraintSet[] {
  return [...series.constraintSets].sort((a, b) => a.effectiveBlock - b.effectiveBlock || a.id - b.id);
}

export function latestSet(series: Pick<Series, "constraintSets">): ConstraintSet | undefined {
  return sortedSets(series).pop();
}

function slotCount(p: Pick<SeriesPoint, "constraintBips" | "backlogs">): number {
  const bips = p.constraintBips;
  return bips !== null && bips.length > 0 ? bips.length : p.backlogs.length;
}

function hasConstraintData(p: Pick<SeriesPoint, "constraintBips" | "backlogs">): boolean {
  return slotCount(p) > 0;
}

/**
 * Segments for every set in the range, oldest set first. A legacy network
 * gets a single pseudo segment. With no sets and a constraints (or unknown)
 * model there is nothing to label: every point is drawn as the unknown split
 * and its backlogs under unknown-slot keys.
 */
export function segmentsFor(series: Pick<Series, "constraintSets" | "points">, model: PricerModel): Segment[] {
  const sets = sortedSets(series);
  if (sets.length === 0) {
    if (model !== "legacy" || !series.points.some(hasConstraintData)) return [];
    return [{ key: contributionKey(0, 0), backlogKey: backlogKey(0, 0), backlogMaxKey: backlogMaxKey(0, 0), setId: 0, index: 0, label: "legacy backlog", color: seriesColor(0), constraint: null }];
  }
  // A set is only usable for a point when its constraint count matches the point's data: the collector can
  // tag blocks with the latest known set while the owner-action scan is still catching up. Such sets are
  // left out and their points fall back to the unknown split, since a set no point agrees with would put
  // empty panels and labels that describe nothing in front of the reader. With no points at all there is
  // nothing to contradict, so every set in the range keeps its segments.
  const usable = sets.filter((set) => series.points.some((p) => p.constraintSetId === set.id && shapeMatches(set, p)));
  const out: Segment[] = [];
  for (const set of series.points.length === 0 ? sets : usable) {
    set.constraints.slice(0, MAX_SERIES).forEach((c, i) => {
      out.push({ key: contributionKey(set.id, i), backlogKey: backlogKey(set.id, i), backlogMaxKey: backlogMaxKey(set.id, i), setId: set.id, index: i, label: segmentLabel(set, i, c), color: seriesColor(i), constraint: c });
    });
  }
  return out;
}

export function shapeMatches(set: Pick<ConstraintSet, "constraints">, p: Pick<SeriesPoint, "constraintBips" | "backlogs">): boolean {
  const n = slotCount(p);
  return n === 0 || set.constraints.length === n;
}

function ownSegments(bySet: Map<number, Segment[]>, p: Pick<SeriesPoint, "constraintSetId" | "constraintBips" | "backlogs">): Segment[] | undefined {
  const candidate = bySet.get(p.constraintSetId);
  const n = slotCount(p);
  return candidate && (n === 0 || candidate.length === Math.min(n, MAX_SERIES)) ? candidate : undefined;
}

function groupBySet(segments: readonly Segment[]): Map<number, Segment[]> {
  const bySet = new Map<number, Segment[]>();
  for (const s of segments) {
    const list = bySet.get(s.setId) ?? [];
    list.push(s);
    bySet.set(s.setId, list);
  }
  return bySet;
}

/**
 * True when some point has no segments to draw under: its set is not in the
 * series, its shape does not match, or the model gives no sets at all. An
 * empty set list is never taken as legacy on its own.
 */
export function hasUnknownSets(series: Pick<Series, "constraintSets" | "points">, model: PricerModel): boolean {
  const bySet = groupBySet(segmentsFor(series, model));
  return series.points.some((p) => ownSegments(bySet, p) === undefined);
}

export function hasUnrecordedSplit(series: Pick<Series, "points">): boolean {
  return series.points.some((p) => p.constraintBips === null);
}

/** True when some point is drawn as the unknown split: its set is unknown, or its split was not recorded. */
export function hasUnknownSplit(series: Pick<Series, "constraintSets" | "points">, model: PricerModel): boolean {
  return hasUnrecordedSplit(series) || hasUnknownSets(series, model);
}

/**
 * How many constraint slots the charts should draw, and so how many the
 * constraint switcher offers: the slots the drawable segments cover, and the
 * slots the points themselves carry. A set whose shape no point matches
 * contributes no segments (see `segmentsFor`) and so no slots, which is what
 * keeps a six-constraint genesis set from offering C1 to C6 over two-slot
 * live data.
 */
export function seriesCount(series: Pick<Series, "constraintSets" | "points">, model: PricerModel = "unknown"): number {
  const fromSegments = Math.max(0, ...segmentsFor(series, model).map((s) => s.index + 1));
  const fromPoints = Math.max(0, ...series.points.map((p) => Math.max(p.backlogs.length, p.constraintBips?.length ?? 0)));
  return Math.min(MAX_SERIES, Math.max(fromSegments, fromPoints));
}

/** Label for backlog panel `index`: every definition that slot had in the range, oldest first; unlabelled when none is known. */
export function slotLabel(series: Pick<Series, "constraintSets" | "points">, index: number, model: PricerModel): string {
  const segments = segmentsFor(series, model).filter((s) => s.index === index);
  if (segments.length === 0) return unknownSlotLabel(index);
  if (segments.length === 1 && segments[0].constraint === null) return segments[0].label;
  const parts = segments.map((s) => (s.constraint ? `${shortConstraintLabel(s.constraint)} (set ${s.setId})` : `set ${s.setId}`));
  return `C${index + 1} · ${parts.join(" then ")}`;
}

/**
 * The unit a load band is measured over, in words: "second", "minute", "15 minutes". The band's
 * meaning changes with the range, so every place that names it says which unit it measured.
 */
export function spreadUnitLabel(seconds: number): string {
  const [width, unit] = seconds % 3600 === 0 ? [seconds / 3600, "hour"] : seconds % 60 === 0 ? [seconds / 60, "minute"] : [seconds, "second"];
  return width === 1 ? unit : `${width} ${unit}s`;
}

export type ChartPoint = {
  t: number;
  feeAvg: number;
  feeMin: number;
  feeMax: number;
  /** Floor in force at the bucket's last block, gwei; drawn as a stepped line. Null when the bucket holds a block with pricing version 0, which recorded no floor. */
  floor: number | null;
  x: number;
  /** Receipt-backed compute gas per second. Null while poster gas or the rate's time divisor is unavailable. */
  gps: number | null;
  /** The lowest and highest compute rate a unit inside the bucket carried, the band around `gps`. Null together when the api measured none. */
  gpsMin: number | null;
  gpsMax: number | null;
  feesEth: number;
  /** The independently known compute-floor, compute-congestion, and poster parts of `feesEth`. */
  floorFeesEth: number | null;
  surplusFeesEth: number | null;
  posterFeesEth: number | null;
  /** The part of `feesEth` whose destination is unknown, null when every part is known. */
  unsplitFeesEth: number | null;
  blocks: number;
  /** The share of the bucket the collector indexed, null when it cannot be measured. */
  coverage: number | null;
  /** Whether the API knows the bucket aggregates are whole. */
  completeness: SeriesCompleteness;
  /**
   * Which kind of partial bucket this is, null for a whole one. Rates and
   * averages are drawn on a partial bucket as they are; the sums are not.
   */
  partial: PartialKind | null;
  replayErrorBips: number;
  /** What the ArbOS versions behind the bucket say the replay is worth, null for one it can vouch for. */
  fidelity: UnvouchedKind | null;
  /** The versions the bucket names, "51 to 61" across an upgrade. Null when it recorded none. */
  arbosVersions: string | null;
  constraintSetId: number;
  /** False when the point's set is not in the series; then its backlogs sit under the `buI` keys. */
  setKnown: boolean;
  /** False when the point's per-constraint split is not drawn under its set (set unknown, or split not recorded); then only `cUnknown` carries x. */
  splitKnown: boolean;
  /** Total x for points whose split is unknown, null otherwise. */
  cUnknown: number | null;
  /** True for the duplicated row that closes a set at the boundary where its successor starts. */
  boundary?: boolean;
  /** Contribution of constraint i of set s to x, keyed cS_I; null while another set is in force (a gap, never a taper to zero). */
  [key: `c${number}_${number}`]: number | null;
  /** Backlog of constraint i of set s in gas, keyed bS_I; null while another set is in force. */
  [key: `b${number}_${number}`]: number | null;
  /** Highest backlog reached inside the bucket for constraint i of set s, keyed bmS_I. */
  [key: `bm${number}_${number}`]: number | null;
  /** Backlog of slot i for points whose set is unknown, keyed buI; null otherwise. */
  [key: `bu${number}`]: number | null;
  /** Highest backlog reached inside the bucket for an unknown-set slot, keyed bmuI. */
  [key: `bmu${number}`]: number | null;
  /** Target of constraint slot i under the point's set, keyed tgtI; absent when unknown. */
  [key: `tgt${number}`]: number | undefined;
};

/**
 * Flattens a Series into chart rows with numbers the axes can scale. Contributions come from the api's
 * start-of-block `constraintBips`, never from end-of-block backlogs, and are divided by 10,000 only for
 * display. A point with a null split keeps its set for backlogs and targets but puts its whole x under
 * `cUnknown`. Poster fees remain visible when only the compute split is unavailable; whatever cannot be
 * assigned to a recorded destination sits under `unsplitFeesEth`, never zero.
 */
export function buildChartPoints(series: Series, model: PricerModel): ChartPoint[] {
  const segments = segmentsFor(series, model);
  const bySet = groupBySet(segments);
  const slots = seriesCount(series, model);
  // Which buckets the collector indexed only part of. A partial bucket is the
  // one still filling only when it runs up to the right edge of the range;
  // one that stops short of it is a bucket indexing only reached part way
  // into, whichever end of the data it sits at.
  const kinds = partialKinds(series.points, { to: series.to, step: bucketWidth(series.resolution, series.points) });
  return series.points.map((p, i) => {
    const own = ownSegments(bySet, p);
    const split = p.constraintBips;
    const feesEth = weiToEthNumber(p.feesWei);
    const floorWei = p.floorFeesWei;
    const surplusWei = p.surplusFeesWei;
    const posterWei = p.posterFeesWei;
    const computeSplitKnown = typeof floorWei === "string" && typeof surplusWei === "string";
    const posterKnown = typeof posterWei === "string";
    const feesWei = BigInt(p.feesWei);
    const assignedWei = (computeSplitKnown ? BigInt(floorWei) + BigInt(surplusWei) : 0n) + (posterKnown ? BigInt(posterWei) : 0n);
    const destinationsKnown = computeSplitKnown && posterKnown;
    const unassignedWei = assignedWei >= 0n && assignedWei <= feesWei ? feesWei - assignedWei : feesWei;
    const pointCoverage = coverageOf(p);
    const row: ChartPoint = {
      t: p.t,
      feeAvg: weiToGweiNumber(p.baseFeeAvg),
      feeMin: weiToGweiNumber(p.baseFeeMin),
      feeMax: weiToGweiNumber(p.baseFeeMax),
      floor: p.minBaseFee === null ? null : weiToGweiNumber(p.minBaseFee),
      x: bipsToXValue(p.exponentBips),
      // Missing and null both mean that receipt-backed compute gas is unknown.
      gps: pointCoverage === null || pointCoverage <= 0 ? null : (p.computeGasPerSecond ?? null),
      // The band is measured over whole units, so it stands whatever the bucket's own coverage is.
      gpsMin: p.computeGasPerSecondMin ?? null,
      gpsMax: p.computeGasPerSecondMax ?? null,
      feesEth,
      floorFeesEth: computeSplitKnown ? weiToEthNumber(floorWei) : null,
      surplusFeesEth: computeSplitKnown ? weiToEthNumber(surplusWei) : null,
      posterFeesEth: posterKnown ? weiToEthNumber(posterWei) : null,
      unsplitFeesEth: destinationsKnown ? null : weiToEthNumber(unassignedWei),
      blocks: p.blocks,
      coverage: pointCoverage,
      completeness: completenessOf(p),
      partial: kinds[i],
      replayErrorBips: p.replayErrorBips,
      fidelity: unvouchedKind(p),
      arbosVersions: versionRange(p),
      constraintSetId: p.constraintSetId,
      setKnown: own !== undefined,
      splitKnown: own !== undefined && split !== null,
      cUnknown: null,
    };
    for (const s of segments) {
      row[s.key] = null;
      row[s.backlogKey] = null;
      row[s.backlogMaxKey] = null;
    }
    for (let i = 0; i < slots; i++) {
      row[unknownBacklogKey(i)] = null;
      row[unknownBacklogMaxKey(i)] = null;
    }
    if (own) {
      for (const s of own) {
        // A split that was never recorded stays null: zero would read as a
        // constraint that contributed nothing, which is a different fact.
        const contribution = split ? split[s.index] : undefined;
        row[s.key] = contribution === undefined ? null : bipsToXValue(contribution);
        row[s.backlogKey] = p.backlogs[s.index] ?? null;
        row[s.backlogMaxKey] = p.backlogsMax[s.index] ?? null;
        if (s.constraint) row[targetKey(s.index)] = s.constraint.target;
      }
    } else {
      for (let i = 0; i < slots; i++) {
        row[unknownBacklogKey(i)] = p.backlogs[i] ?? null;
        row[unknownBacklogMaxKey(i)] = p.backlogsMax[i] ?? null;
      }
    }
    if (!row.splitKnown) row.cUnknown = bipsToXValue(p.exponentBips);
    return row;
  });
}

/** Which drawn series a row belongs to: its set when known (with or without a recorded split), otherwise the unknown split. */
function drawnSeriesOf(row: ChartPoint): string {
  return `${row.setKnown ? row.constraintSetId : "unknown"}:${row.splitKnown ? "split" : "unsplit"}`;
}

/**
 * Rows for the stacked and per-set charts: wherever the set in force changes, a duplicate of the boundary
 * bucket is inserted first, carrying the previous set's contributions, backlogs and targets at the new
 * bucket's time, so the outgoing series ends with a vertical edge rather than a taper across the bucket.
 * Everything else on the duplicate is the new bucket's, so the shared lines gain a zero-length segment.
 */
export function withSetBoundaries(rows: readonly ChartPoint[]): ChartPoint[] {
  const out: ChartPoint[] = [];
  for (let i = 0; i < rows.length; i++) {
    const row = rows[i];
    const prev = i > 0 ? rows[i - 1] : undefined;
    if (prev && drawnSeriesOf(prev) !== drawnSeriesOf(row)) {
      const edge: ChartPoint = { ...row, boundary: true, constraintSetId: prev.constraintSetId, setKnown: prev.setKnown, splitKnown: prev.splitKnown, cUnknown: prev.cUnknown };
      for (const key of Object.keys(prev)) {
        if (/^(c\d+_\d+|b\d+_\d+|bm\d+_\d+|bu\d+|bmu\d+|tgt\d+)$/.test(key)) {
          const k = key as `c${number}_${number}`;
          edge[k] = prev[k];
        }
      }
      for (const key of Object.keys(row)) {
        if (/^tgt\d+$/.test(key) && !(key in prev)) delete edge[key as `tgt${number}`];
      }
      out.push(edge);
    }
    out.push(row);
  }
  return out;
}

/** The most tick marks a gauge draws, whatever its scale; a billion windows must not become a billion elements. */
export const MAX_GAUGE_MARKS = 24;

/** The largest integer a double represents exactly; above it a ratio is taken in BigInt instead. */
const MAX_EXACT = BigInt(Number.MAX_SAFE_INTEGER);
/** Fixed-point scale for ratios of uint64-scale integers. */
const FRACTION_SCALE = 1_000_000_000_000n;

/**
 * `numerator / denominator` as a bounded, non-negative fraction, computed on
 * integers. Both sides divide exactly as doubles in every ordinary case;
 * above 2^53 the ratio is taken in BigInt at a fixed scale, so a uint64-scale
 * threshold keeps its meaning instead of being rounded away. Only the bounded
 * result becomes a number.
 */
export function bigFraction(numerator: bigint, denominator: bigint): number {
  if (denominator <= 0n || numerator <= 0n) return 0;
  if (numerator <= MAX_EXACT && denominator <= MAX_EXACT) return Number(numerator) / Number(denominator);
  return Number((numerator * FRACTION_SCALE) / denominator) / Number(FRACTION_SCALE);
}

/** Ceiling of `a / b` for non-negative integers; one for an empty numerator or denominator. */
function ceilScale(a: bigint, b: bigint): bigint {
  if (a <= 0n || b <= 0n) return 1n;
  return (a + b - 1n) / b;
}

/**
 * Positions (0 to 1) of the window boundaries on a gauge that spans `scale`
 * windows: every boundary when there are few, every k-th otherwise, so at
 * most MAX_GAUGE_MARKS are drawn however large the scale.
 */
export function gaugeMarks(scale: number, max = MAX_GAUGE_MARKS): number[] {
  if (!Number.isFinite(scale) || scale <= 1) return [];
  const every = Math.ceil(scale / (max + 1));
  const out: number[] = [];
  for (let m = every; m < scale; m += every) out.push(m / scale);
  return out;
}

/** What one constraint's backlog gauge spans, and where the backlog sits on it. */
export type ConstraintGauge = { scale: number; fraction: number; marks: number[]; denominator: number };

/**
 * What a constraint's backlog gauge spans: `scale` windows of target, marks at
 * each window boundary. The window of target is the pricer's own divisor,
 * `SaturatingUMul(window, target)` cast into bips, so a uint64-scale parameter
 * that saturates in nitro saturates here too and the gauge cannot promise a
 * free region the pricer does not give.
 */
export function constraintGauge(c: { target: number; window: number }, backlog: number): ConstraintGauge {
  const denominator = saturatingCastToBips(saturatingUMul(toUint64(c.window), toUint64(c.target)));
  if (denominator <= 0n) return { scale: 1, fraction: 0, marks: [], denominator: 0 };
  const gas = toUint64(backlog);
  const scale = ceilScale(gas, denominator);
  return { scale: Number(scale), fraction: bigFraction(gas, denominator * scale), marks: gaugeMarks(Number(scale)), denominator: Number(denominator) };
}

/**
 * The right-hand end of a backlog gauge, in the reader's terms rather than in
 * the model's: how many windows of target the bar spans, and the gas that
 * comes to. "4 windows of target (13.8 Tgas)" says what the far end is
 * without asking anyone to multiply two parameters together first.
 */
export function gaugeSpanLabel(count: number, unitGas: number, one: string, many: string): string {
  return `${formatInteger(count)} ${count === 1 ? one : many} (${formatGas(count * unitGas)})`;
}

/** The right-hand end of a constraint's gauge: whole windows of target. */
export function constraintGaugeSpanLabel(gauge: Pick<ConstraintGauge, "scale" | "denominator">): string {
  return gaugeSpanLabel(gauge.scale, gauge.denominator, "window of target", "windows of target");
}

/**
 * What a gauge's far-end label opens as a note: the lines the panel draws, and
 * the same facts in one string for a reader who never gets the panel. The
 * description restates the label because the panel replaces it for a screen
 * reader rather than adding to it.
 */
export type GaugeNote = { lines: string[]; description: string };

/**
 * A note from the label it opens on, the equation that defines its unit and
 * the prose that says what the unit does. The equation leads because it is the
 * figure the reader is looking at; it carries no full stop of its own, so the
 * description supplies one.
 */
function gaugeNote(label: string, equation: string, prose: readonly string[]): GaugeNote {
  return { lines: [equation, ...prose], description: `${label}. ${equation}. ${prose.join(" ")}`.trim() };
}

/** What the gauge spans when the pricer's own divisor is zero and there is nothing to divide by. */
const NO_CONSTRAINT_SCALE = "no scale: the target or the window is zero";

/**
 * What the far end of a constraint's gauge means. Three things the bar cannot
 * say on its own: what one window of target is in gas, that a full one is
 * exactly 1.0 of x, and that the span is not a fixed ceiling but the next
 * whole window above the backlog, so the far end moves out as the backlog
 * crosses one rather than the fill approaching a fixed edge.
 */
export function constraintGaugeNote(c: { target: number; window: number }, gauge: Pick<ConstraintGauge, "scale" | "denominator">): GaugeNote {
  const label = constraintGaugeSpanLabel(gauge);
  if (gauge.denominator <= 0) return gaugeNote(label, NO_CONSTRAINT_SCALE, []);
  return gaugeNote(label, `1 window of target = ${formatGasPerSecond(c.target)} × ${formatDuration(c.window)} = ${formatGas(gauge.denominator)}`, [
    "The gas the chain uses in one whole window at exactly the target rate. A backlog of one window adds exactly 1.0 to x.",
    "The bar spans whole windows, so each mark is one more unit of x and the far end moves out as the backlog crosses one.",
  ]);
}

/**
 * The right-hand end of the legacy gauge: whole tolerance thresholds where
 * the pricer has a free region, whole units of x where it has none.
 */
export function legacyGaugeSpanLabel(gauge: LegacyGauge): string {
  if (gauge.free > 0) return gaugeSpanLabel(Math.round(gauge.span / gauge.free), gauge.free, "tolerance threshold", "tolerance thresholds");
  if (gauge.unit > 0) return gaugeSpanLabel(Math.round(gauge.span / gauge.unit), gauge.unit, "unit of x", "units of x");
  return "no scale (zero inertia or speed limit)";
}

/** The same note for the legacy gauge, in the legacy pricer's own terms. */
export function legacyGaugeNote(gauge: LegacyGauge): GaugeNote {
  const label = legacyGaugeSpanLabel(gauge);
  if (gauge.free > 0)
    return gaugeNote(label, `1 tolerance threshold = tolerance × speed limit = ${formatGas(gauge.free)}`, [
      "Below the mark the pricer charges nothing at all, so a backlog only starts pricing past it.",
      "The bar spans whole thresholds, so the far end moves out as the backlog crosses one.",
    ]);
  if (gauge.unit > 0)
    return gaugeNote(label, `1 unit of x = inertia × speed limit = ${formatGas(gauge.unit)}`, [
      "The gas that adds exactly 1.0 to x. There is no free region here: every unit of backlog prices.",
      "The bar spans whole units, so each mark is one more unit of x and the far end moves out as the backlog crosses one.",
    ]);
  return gaugeNote(label, "no scale: the inertia or the speed limit is zero", []);
}

export type LegacyGauge = {
  /** Gas that is free before the pricer reacts: tolerance times the speed limit. */
  free: number;
  /** Gas per whole unit of x: inertia times the speed limit. */
  unit: number;
  /** Right edge of the gauge in gas; zero when nothing can be drawn. */
  span: number;
  fraction: number;
  marks: number[];
};

/**
 * The legacy gauge. Both thresholds are the pricer's own: the free region is `tolerance * speedLimit` as a
 * plain uint64 multiply that wraps exactly as nitro's does (a wrapped threshold of zero shows no free
 * region, since the pricer then charges from the first unit of gas), and the unit of x is the saturating
 * `inertia * speedLimit` cast into bips. With a free region the span is a whole number of thresholds, at
 * least two so the threshold sits inside the bar; without one it is whole units of x with a mark at each.
 * Zero inertia or speed limit gives an empty gauge rather than NaN.
 */
export function legacyGauge(legacy: { speedLimit: number; inertia: number; tolerance: number }, backlog: number): LegacyGauge {
  const speedLimit = toUint64(legacy.speedLimit);
  const free = BigInt.asUintN(64, toUint64(legacy.tolerance) * speedLimit);
  const unit = saturatingCastToBips(saturatingUMul(toUint64(legacy.inertia), speedLimit));
  const gas = toUint64(backlog);
  if (free > 0n) {
    const scale = ceilScale(gas, free) + (gas > 0n ? 1n : 0n);
    const bounded = scale < 2n ? 2n : scale;
    const span = free * bounded;
    return { free: Number(free), unit: Number(unit), span: Number(span), fraction: bigFraction(gas, span), marks: [1 / Number(bounded)] };
  }
  if (unit > 0n) {
    const scale = ceilScale(gas, unit);
    const span = unit * scale;
    return { free: 0, unit: Number(unit), span: Number(span), fraction: bigFraction(gas, span), marks: gaugeMarks(Number(scale)) };
  }
  return { free: 0, unit: 0, span: 0, fraction: 0, marks: [] };
}

/** Sum of a wei-string field over points, as ETH. */
export function sumFeesEth(points: readonly Pick<SeriesPoint, "feesWei">[]): number {
  let total = 0n;
  for (const p of points) total += BigInt(p.feesWei);
  return weiToEthNumber(total);
}

/** Sum of a wei-string field over points, as ETH. */
export function sumWeiEth<K extends string>(points: readonly Record<K, string>[], key: K): number {
  let total = 0n;
  for (const p of points) total += BigInt(p[key]);
  return weiToEthNumber(total);
}

/** Sum of a nullable wei-string field over the points that carry it, as ETH, and how many points were left out for lacking it. */
export function sumKnownWeiEth<K extends string>(points: readonly { [P in K]?: string | null }[], key: K): { eth: number; unknown: number } {
  let total = 0n;
  let unknown = 0;
  for (const p of points) {
    const value = p[key];
    if (typeof value !== "string") unknown += 1;
    else total += BigInt(value);
  }
  return { eth: weiToEthNumber(total), unknown };
}

/** Span in seconds covered by the points (first to last bucket start plus one bucket). */
export function spanSeconds(points: readonly { t: number }[]): number {
  if (points.length < 2) return points.length === 1 ? 1 : 0;
  const step = points[1].t - points[0].t;
  return points[points.length - 1].t - points[0].t + step;
}

export function bucketStart(t: number, bucketSeconds: number): number {
  return Math.floor(t / bucketSeconds) * bucketSeconds;
}

export type PosterFeeBucket = { t: number; posterEth: number | null; coverage: number | null; completeness: SeriesCompleteness };

type PosterFeeSource = { t: number; posterWei: bigint; known: boolean; coverage: number | null; completeness: SeriesCompleteness };

type PosterFeeAccumulator = { t: number; posterWei: bigint; known: boolean; coveredSeconds: number; coverageKnown: boolean; completeness: SeriesCompleteness };

function mergeCompleteness(left: SeriesCompleteness, right: SeriesCompleteness): SeriesCompleteness {
  if (left === "unknown" || right === "unknown") return "unknown";
  return left === "partial" || right === "partial" ? "partial" : "complete";
}

/** Aggregates poster fees without turning an unavailable or incomplete source interval into zero. */
export function resamplePosterFees(points: readonly Pick<SeriesPoint, "t" | "posterFeesWei" | "coverage" | "completeness">[], bucketSeconds: number, sourceBucketSeconds: number): Map<number, PosterFeeBucket> {
  const sources = new Map<number, PosterFeeSource>();
  for (const p of points) {
    const coverage = coverageOf(p);
    const completeness = completenessOf(p);
    const source = sources.get(p.t) ?? { t: p.t, posterWei: 0n, known: true, coverage, completeness };
    if (typeof p.posterFeesWei === "string") source.posterWei += BigInt(p.posterFeesWei);
    else source.known = false;
    source.completeness = mergeCompleteness(source.completeness, completeness);
    source.coverage = source.coverage === null || coverage === null ? null : Math.min(source.coverage, coverage);
    sources.set(p.t, source);
  }
  const out = new Map<number, PosterFeeAccumulator>();
  for (const source of sources.values()) {
    const start = bucketStart(source.t, bucketSeconds);
    const acc = out.get(start) ?? { t: start, posterWei: 0n, known: true, coveredSeconds: 0, coverageKnown: true, completeness: "complete" as const };
    acc.posterWei += source.posterWei;
    acc.known &&= source.known;
    acc.completeness = mergeCompleteness(acc.completeness, source.completeness);
    if (source.coverage === null) acc.coverageKnown = false;
    else acc.coveredSeconds += sourceBucketSeconds * source.coverage;
    out.set(start, acc);
  }
  return new Map([...out.entries()].map(([t, acc]) => {
    const coverage = acc.coverageKnown ? Math.min(1, acc.coveredSeconds / bucketSeconds) : null;
    const completeness = coverage === null ? "unknown" : acc.completeness === "unknown" ? "unknown" : coverage < 1 || acc.completeness === "partial" ? "partial" : "complete";
    return [t, { t, posterEth: acc.known ? weiToEthNumber(acc.posterWei) : null, coverage, completeness }];
  }));
}

export type BatchBucket = { t: number; weiSpent: bigint; batches: number };

/** Aggregates batch reports into buckets of `bucketSeconds`, so several reports in one bucket become one row. */
export function resampleBatches(batches: readonly Pick<BatchPoint, "t" | "weiSpent" | "batches">[], bucketSeconds: number): BatchBucket[] {
  const out = new Map<number, BatchBucket>();
  for (const b of batches) {
    const t = bucketStart(b.t, bucketSeconds);
    const acc = out.get(t) ?? { t, weiSpent: 0n, batches: 0 };
    acc.weiSpent += BigInt(b.weiSpent);
    acc.batches += b.batches;
    out.set(t, acc);
  }
  return [...out.values()].sort((a, b) => a.t - b.t);
}

export type CostRow = { t: number; attributedCostEth: number | null; posterFeesEth: number | null; batches: number; coverage: number | null; completeness: SeriesCompleteness };

/**
 * Joins batch spend with poster fees over the union of their buckets. A bucket
 * with no report has zero attributed spend; a bucket with no fee observation
 * keeps that side null.
 */
export function joinCosts(batches: readonly Pick<BatchPoint, "t" | "weiSpent" | "batches">[], fees: Map<number, PosterFeeBucket>, bucketSeconds = 1): CostRow[] {
  const costs = new Map(resampleBatches(batches, bucketSeconds).map((b) => [b.t, b]));
  const times = [...new Set([...costs.keys(), ...fees.keys()])].sort((a, b) => a - b);
  return times.map((t) => {
    const cost = costs.get(t);
    const fee = fees.get(t);
    return {
      t,
      attributedCostEth: cost ? weiToEthNumber(cost.weiSpent) : 0,
      posterFeesEth: fee?.posterEth ?? null,
      batches: cost?.batches ?? 0,
      coverage: fee?.coverage ?? null,
      completeness: fee?.completeness ?? "unknown",
    };
  });
}

/** Points for the P4 versus e^x comparison, x in [0, max]. */
export function taylorCurve(p4: (x: number) => number, exp: (x: number) => number, max = 5, step = 0.1): { x: number; p4: number; exp: number }[] {
  const out: { x: number; p4: number; exp: number }[] = [];
  for (let i = 0; i * step <= max + 1e-9; i++) {
    const x = Math.round(i * step * 100) / 100;
    out.push({ x, p4: p4(x), exp: exp(x) });
  }
  return out;
}

/** Log-axis domain padding: a clean pair of bounds around the data. */
export function logDomain(values: readonly number[], floor?: number): [number, number] {
  const positive = values.filter((v) => Number.isFinite(v) && v > 0);
  if (floor !== undefined && floor > 0) positive.push(floor);
  if (positive.length === 0) return [0.001, 1];
  const min = Math.min(...positive);
  const max = Math.max(...positive);
  return [10 ** Math.floor(Math.log10(min)), 10 ** Math.ceil(Math.log10(max * 1.0001))];
}
