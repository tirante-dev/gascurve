import type { ActivitySeries, TicketSeries } from "@/types";
import { formatPercent, toBigInt, weiToEthNumber, weiToGweiNumber } from "@/utils/format";

/**
 * One step of the tip charts. Null values are steps whose activity is unknown or that hold no stored
 * buckets at all, drawn as breaks. The gwei figures are for drawing; tooltips read the exact wei.
 */
export type TipRow = {
  t: number;
  blocks: number;
  /** Tips paid in the step, ETH. */
  tips: number | null;
  /** Median and 90th percentile tip, gwei per gas; null also when nobody tipped. */
  p50: number | null;
  p90: number | null;
  p50Wei: string | null;
  p90Wei: string | null;
  /** Share of transactions that tipped, 0 to 1. */
  tipped: number | null;
  txs: number | null;
  tippedTxs: number | null;
};

const positiveWei = (wei: string | undefined): string | null => (wei !== undefined && toBigInt(wei) > 0n ? wei : null);

/** A row for every step of the range, so a span the api has nothing for breaks the line rather than being bridged. */
export function tipRows(series: ActivitySeries): TipRow[] {
  const byStep = new Map(series.points.map((p) => [p.t, p]));
  const rows: TipRow[] = [];
  for (let t = series.start; t < series.end; t += series.step) {
    const point = byStep.get(t);
    const a = point?.activity ?? null;
    if (a === null) {
      rows.push({ t, blocks: point?.blocks ?? 0, tips: null, p50: null, p90: null, p50Wei: null, p90Wei: null, tipped: null, txs: null, tippedTxs: null });
      continue;
    }
    const p50Wei = positiveWei(a.tipPrice?.p50);
    const p90Wei = positiveWei(a.tipPrice?.p90);
    rows.push({
      t,
      blocks: point?.blocks ?? 0,
      tips: weiToEthNumber(a.tipsWei),
      p50: p50Wei === null ? null : weiToGweiNumber(p50Wei),
      p90: p90Wei === null ? null : weiToGweiNumber(p90Wei),
      p50Wei,
      p90Wei,
      tipped: a.txs > 0 ? a.tipped / a.txs : 0,
      txs: a.txs,
      tippedTxs: a.tipped,
    });
  }
  return rows;
}

/** Whether any step has a tip price to draw: a log axis over nothing has no domain. */
export function hasTipPrices(rows: readonly TipRow[]): boolean {
  return rows.some((r) => r.p50 !== null || r.p90 !== null);
}

/** A raw token amount as a number of whole tokens. Precise enough to draw, never to sum for display. */
export function tokenNumber(raw: string, decimals: number): number {
  const v = toBigInt(raw);
  const unit = 10n ** BigInt(decimals);
  return Number(v / unit) + Number(v % unit) / Number(unit);
}

/** One step of the Fast Feed chart, in whole tokens. Prices are null in a step with no sale. */
export type FeedRow = { t: number; tickets: number; buyers: number; priceMin: number | null; priceMax: number | null; revenue: number };

/**
 * A row for every step of the range, zero where nothing sold: the api leaves those steps out, and a
 * stepped area would otherwise carry the last sale across them.
 */
export function feedRows(feed: TicketSeries, start: number, end: number, step: number): FeedRow[] {
  const sold = new Map(feed.points.map((p) => [p.t, p]));
  const rows: FeedRow[] = [];
  for (let t = Math.floor(start / step) * step; t < end; t += step) {
    const p = sold.get(t);
    rows.push(
      p === undefined
        ? { t, tickets: 0, buyers: 0, priceMin: null, priceMax: null, revenue: 0 }
        : { t, tickets: p.tickets, buyers: p.buyers, priceMin: tokenNumber(p.priceMin, feed.decimals), priceMax: tokenNumber(p.priceMax, feed.decimals), revenue: tokenNumber(p.revenue, feed.decimals) },
    );
  }
  return rows;
}

/** Revenue and tickets over the range, summed exactly in the token's smallest unit. */
export function feedTotals(feed: TicketSeries): { revenue: string; tickets: number } {
  let revenue = 0n;
  let tickets = 0;
  for (const p of feed.points) {
    revenue += toBigInt(p.revenue);
    tickets += p.tickets;
  }
  return { revenue: revenue.toString(), tickets };
}

/**
 * What the totals stand for when part of the range is unknown: the blocks stored before receipts were
 * aggregated and not yet backfilled. Null when every block is covered.
 */
export function coverageNote(series: ActivitySeries): string | null {
  if (series.blocks === 0 || series.knownBlocks === series.blocks) return null;
  if (series.knownBlocks === 0) return "No block in this range has its transactions aggregated yet. History is backfilled newest first.";
  return `Totals cover ${formatPercent(series.knownBlocks / series.blocks)} of the blocks in this range. The rest are still being backfilled from receipts.`;
}

const MINUTE = 60;
const DAY = 86_400;
const TICK_STEPS = [MINUTE, 2 * MINUTE, 5 * MINUTE, 15 * MINUTE, 3_600, 3 * 3_600, 6 * 3_600, 12 * 3_600, DAY, 2 * DAY, 7 * DAY, 14 * DAY, 30 * DAY];
const MAX_TICKS = 6;

/**
 * Round local times across [start, end]: the finest step that keeps to MAX_TICKS. Ticks are laid out
 * on the reader's calendar rather than added as seconds, so a day tick stays on midnight across a
 * daylight saving change.
 */
export function timeTicks(start: number, end: number): number[] {
  const span = end - start;
  const step = TICK_STEPS.find((s) => span / s <= MAX_TICKS) ?? TICK_STEPS[TICK_STEPS.length - 1];
  const ticks = new Set<number>();
  const first = new Date(start * 1000);
  for (let day = new Date(first.getFullYear(), first.getMonth(), first.getDate()); day.getTime() / 1000 <= end; day = new Date(day.getFullYear(), day.getMonth(), day.getDate() + 1)) {
    const [y, m, d] = [day.getFullYear(), day.getMonth(), day.getDate()];
    if (step >= DAY) {
      // Count days from a fixed calendar origin, so a range shows the same dates whenever it starts.
      if (Math.round(Date.UTC(y, m, d) / 1000 / DAY) % (step / DAY) === 0) ticks.add(day.getTime() / 1000);
      continue;
    }
    for (let minute = 0; minute < 24 * 60; minute += step / MINUTE) ticks.add(new Date(y, m, d, 0, minute).getTime() / 1000);
  }
  return [...ticks].filter((t) => t >= start && t <= end).sort((a, b) => a - b);
}
