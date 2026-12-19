import { describe, expect, it, vi } from "vitest";
import type { BlockPoint, LiveSnapshot } from "@/types";
import { contributionsBips } from "./pricer";
import {
  approach,
  assignPlaces,
  AVERAGE_WINDOW_S,
  averageBacklog,
  bipsFor,
  createFrameStore,
  definitionOf,
  DISPLAY_INTERVAL_MS,
  drained,
  isShortWindow,
  liveNow,
  NO_PLACES,
  placeBlocks,
  placeOf,
  SAWTOOTH_WINDOW_S,
  sawtoothChart,
  sawtoothSamples,
  SHORT_WINDOW_S,
  signatureOf,
  targetValues,
  tweenValues,
  TWEEN_TAU_MS,
} from "./smoothing";

function block(number: number, ts: number, backlogs: number[]): BlockPoint {
  return { number, ts, gasUsed: 4_000_000, posterGas: 0, baseFee: "399726000", predictedBaseFee: "399726000", backlogs, constraintBips: [], exponentBips: 0, minBaseFee: "20000000", anchored: false };
}

const snapshot: LiveSnapshot = {
  chainId: 4663,
  sampledAt: "2026-09-06T07:20:00Z",
  block: { number: 100, ts: 1000, gasUsed: 4_021_130, baseFee: "399726000", txCount: 90 },
  baseFee: "399726000",
  minBaseFee: "20000000",
  multiplierBips: 199_863,
  exponentBips: 32_425,
  model: "constraints",
  constraints: [
    { target: 60_000_000, window: 15, backlog: 3_111_506, exponentBips: 34 },
    { target: 40_000_000, window: 86_400, backlog: 11_194_391_810_886, exponentBips: 32_391 },
  ],
  prices: { perL2Tx: "0", perL1CalldataByte: "0", perL2Storage: "0", perArbGasBase: "20000000", perArbGasCongestion: "379726000", perArbGasTotal: "399726000" },
  gasPerSecond: { s10: 38_000_000, s60: 40_500_000 },
  computeGasPerSecond: { s10: 38_000_000, s60: 40_500_000 },
  replayErrorBips: 2,
  ethUsd: null,
};

/** A sawtooth: ten blocks a second each adding 4M, the drain landing at each second boundary. */
function sawtooth(seconds: number, lastTs: number, perSecond = 10): BlockPoint[] {
  const out: BlockPoint[] = [];
  let n = 1;
  for (let ts = lastTs - seconds + 1; ts <= lastTs; ts++) {
    for (let k = 0; k < perSecond; k++) out.push(block(n++, ts, [(k + 1) * 4_000_000, 11_194_391_810_886 - (lastTs - ts) * 40_000_000]));
  }
  return out;
}

describe("constants", () => {
  it("are what the owner asked for", () => {
    expect(DISPLAY_INTERVAL_MS).toBe(250);
    expect(TWEEN_TAU_MS).toBe(300);
    expect(SHORT_WINDOW_S).toBe(60);
    expect(AVERAGE_WINDOW_S).toBe(2);
    expect(SAWTOOTH_WINDOW_S).toBe(15);
  });
});

describe("isShortWindow", () => {
  it("is true up to 60 s and never for the zero legacy placeholder", () => {
    expect(isShortWindow(15)).toBe(true);
    expect(isShortWindow(60)).toBe(true);
    expect(isShortWindow(61)).toBe(false);
    expect(isShortWindow(86_400)).toBe(false);
    expect(isShortWindow(0)).toBe(false);
  });
});

describe("averageBacklog and sawtoothSamples", () => {
  const blocks = sawtooth(20, 1000);

  it("averages the per-block backlog over the last two timestamp seconds", () => {
    // Twenty blocks at 4M, 8M, ... 40M twice: the mean of the sawtooth.
    expect(averageBacklog(blocks, 0, 1000)).toBe(22_000_000);
    expect(averageBacklog(blocks, 0, 1000, 1)).toBe(22_000_000);
    // The long window is steady within a second and drains 40M per second.
    expect(averageBacklog(blocks, 1, 1000)).toBe(11_194_391_810_886 - 20_000_000);
  });

  it("leaves out blocks priced under another constraint definition", () => {
    // Blocks 191 to 200 are the second of the sawtooth ending at 1000; a
    // definition that took effect at block 196 excludes the earlier half.
    expect(averageBacklog(blocks, 0, 1000, 1, 196)).toBe(32_000_000);
    expect(averageBacklog(blocks, 0, 1000, AVERAGE_WINDOW_S, 196)).toBe(32_000_000);
    // Nothing in the ring is under the new definition yet: the caller falls back to the sample.
    expect(averageBacklog(blocks, 0, 1000, AVERAGE_WINDOW_S, 1000)).toBeNull();
    const v = targetValues(snapshot, blocks, 0, 1000);
    expect(v.backlogs[0]).toBe(3_111_506);
    expect(targetValues(snapshot, blocks, 0, 196).backlogs[0]).toBe(32_000_000);
  });

  it("returns null when the ring has nothing recent, and skips blocks newer than the sample", () => {
    expect(averageBacklog([], 0, 1000)).toBeNull();
    expect(averageBacklog(blocks, 0, 1005)).toBeNull();
    expect(averageBacklog(blocks, 0, 999)).toBe(22_000_000);
    expect(averageBacklog(blocks, 2, 1000)).toBeNull();
    expect(averageBacklog([block(1, 1000, [5]), block(2, 1000, [])], 0, 1000)).toBe(5);
  });

  it("extracts the raw sawtooth over the last fifteen seconds, oldest first", () => {
    const samples = sawtoothSamples(blocks, 0, 1000);
    expect(samples).toHaveLength(150);
    expect(samples[0]).toEqual({ number: 51, ts: 986, gasUsed: 4_000_000, backlog: 4_000_000 });
    expect(samples[samples.length - 1]).toEqual({ number: 200, ts: 1000, gasUsed: 4_000_000, backlog: 40_000_000 });
    // Within a second the backlog only climbs; at each boundary it falls.
    for (let i = 1; i < samples.length; i++) {
      if (samples[i].ts === samples[i - 1].ts) expect(samples[i].backlog).toBeGreaterThan(samples[i - 1].backlog);
      else expect(samples[i].backlog).toBeLessThan(samples[i - 1].backlog);
    }
    expect(sawtoothSamples(blocks, 0, 1000, 1)).toHaveLength(10);
    expect(sawtoothSamples(blocks, 0, 950)).toEqual([]);
    expect(sawtoothSamples(blocks, 5, 1000)).toEqual([]);
  });

  it("places the sawtooth on a clock-anchored axis", () => {
    const samples = sawtoothSamples(blocks, 0, 1000);
    // The wall clock at the start of the second after the newest block.
    const chart = sawtoothChart(samples, 1_001_000);
    expect(chart).toHaveLength(samples.length);
    // The span reaches back a whole window: the ten blocks of a second are
    // spread evenly across the second they belong to.
    expect(chart[0].x).toBeCloseTo(-SAWTOOTH_WINDOW_S);
    expect(chart[1].x).toBeCloseTo(-SAWTOOTH_WINDOW_S + 0.1);
    expect(chart[chart.length - 1].x).toBeCloseTo(-0.1);
    expect(chart.every((p, i) => i === 0 || p.x > chart[i - 1].x)).toBe(true);
    expect(chart[chart.length - 1]).toMatchObject({ number: 200, gasUsed: 4_000_000, backlog: 40_000_000 });
    // A single block sits at the start of its second.
    expect(sawtoothChart([{ number: 1, ts: 1000, gasUsed: 5, backlog: 7 }], 1_001_000)).toEqual([{ x: -1, number: 1, ts: 1000, gasUsed: 5, backlog: 7 }]);
    expect(sawtoothChart([{ number: 1, ts: 980, gasUsed: 5, backlog: 7 }, { number: 2, ts: 1000, gasUsed: 5, backlog: 8 }], 1_001_000)).toEqual([{ x: -1, number: 2, ts: 1000, gasUsed: 5, backlog: 8 }]);
    expect(sawtoothChart([], 1000)).toEqual([]);
  });

  it("never moves a placed sample when another lands in the newest second", () => {
    const samples = sawtoothSamples(blocks, 0, 1000);
    const before = sawtoothChart(samples.slice(0, 143), 1_001_000).map((p) => p.x);
    const after = sawtoothChart(samples.slice(0, 144), 1_001_000).map((p) => p.x);
    expect(after.slice(0, 143)).toEqual(before);
  });
});

describe("targetValues", () => {
  it("projects long windows, averages short ones and prices both through the pricer", () => {
    const blocks = sawtooth(20, 1000);
    const v = targetValues(snapshot, blocks, 0.5);
    expect(v.baseFeeGwei).toBeCloseTo(0.399726);
    expect(v.multiplier).toBeCloseTo(19.9863);
    expect(v.gasPerSecond10).toBe(38_000_000);
    expect(v.gasPerSecond60).toBe(40_500_000);
    expect(v.transferEth).toBeCloseTo(8.394246e-6, 12);
    expect(v.swapEth).toBeCloseTo(5.99589e-5, 10);
    expect(v.exponent).toBeCloseTo(3.2425);
    // The short window shows the 2 s average, not the sample; the long one drains 20M in half a second.
    expect(v.backlogs).toEqual([22_000_000, 11_194_391_810_886 - 20_000_000]);
    // 22M / (60M × 15) = 0.0244 → 244 bips; the long window's share dominates.
    expect(v.bips[0]).toBe(244);
    expect(v.bips[1]).toBe(32_391);
    expect(v.shares[0]).toBeCloseTo(244 / (244 + 32_391));
    expect(v.shares[0] + v.shares[1]).toBeCloseTo(1);
  });

  it("falls back to the sampled backlog for a short window when no block is recent", () => {
    const v = targetValues(snapshot, [], 0);
    expect(v.backlogs).toEqual([3_111_506, 11_194_391_810_886]);
    expect(v.bips).toEqual([34, 32_391]);
    // Nothing drains before any time has passed, and the projection never goes negative.
    expect(targetValues(snapshot, [], 1e9).backlogs[1]).toBe(0);
  });

  it("drains the legacy backlog at the speed limit and prices it with the legacy exponent", () => {
    const legacy: LiveSnapshot = { ...snapshot, model: "legacy", constraints: [], legacy: { speedLimit: 7_000_000, inertia: 102, tolerance: 10, backlog: 97_000_000 } };
    const v = targetValues(legacy, [], 1);
    expect(v.backlogs).toEqual([90_000_000]);
    expect(v.bips).toEqual([280]);
    expect(v.shares).toEqual([1]);
    expect(targetValues(legacy, [], 100).bips).toEqual([0]);
    expect(targetValues(legacy, [], 100).shares).toEqual([0]);
  });

  it("drains without going below zero", () => {
    expect(drained(100, 10, 5)).toBe(50);
    expect(drained(100, 10, 50)).toBe(0);
    expect(drained(100, 10, -5)).toBe(100);
  });
});

describe("approach", () => {
  it("closes the gap exponentially with the time constant and settles exactly", () => {
    const after = approach(0, 100, 300);
    expect(after).toBeCloseTo(100 * (1 - Math.exp(-1)));
    expect(approach(0, 100, 0)).toBe(0);
    expect(approach(50, 50, 16)).toBe(50);
    // Iterating converges to the target itself, not to within a float of it.
    let v = 0;
    for (let i = 0; i < 500; i++) v = approach(v, 1, 16);
    expect(v).toBe(1);
    v = 1e13;
    for (let i = 0; i < 500; i++) v = approach(v, 1e13 + 1e9, 16);
    expect(v).toBe(1e13 + 1e9);
  });

  it("snaps when either side is not finite or the time constant is off", () => {
    expect(approach(Number.NaN, 5, 16)).toBe(5);
    expect(approach(1, Number.POSITIVE_INFINITY, 16)).toBe(Number.POSITIVE_INFINITY);
    expect(approach(1, 5, 16, 0)).toBe(5);
    expect(approach(1, 5, -16)).toBe(1);
  });
});

describe("tweenValues", () => {
  const blocks = sawtooth(20, 1000);
  const target = targetValues(snapshot, blocks, 0);

  it("eases every field toward the target and returns the same object when nothing moves", () => {
    const start = targetValues({ ...snapshot, baseFee: "200000000", multiplierBips: 100_000, exponentBips: 20_000, gasPerSecond: { s10: 1, s60: 2 }, computeGasPerSecond: { s10: 1, s60: 2 } }, [], 0);
    const mid = tweenValues(start, target, 300);
    const k = 1 - Math.exp(-1);
    expect(mid.baseFeeGwei).toBeCloseTo(0.2 + (0.399726 - 0.2) * k);
    expect(mid.multiplier).toBeCloseTo(10 + (19.9863 - 10) * k);
    expect(mid.exponent).toBeCloseTo(2 + (3.2425 - 2) * k);
    expect(mid.gasPerSecond10).toBeCloseTo(1 + (38_000_000 - 1) * k);
    expect(mid.gasPerSecond60).toBeCloseTo(2 + (40_500_000 - 2) * k);
    expect(mid.transferEth).toBeCloseTo(start.transferEth + (target.transferEth - start.transferEth) * k, 12);
    expect(mid.swapEth).toBeCloseTo(start.swapEth + (target.swapEth - start.swapEth) * k, 12);
    expect(mid.backlogs[0]).toBeCloseTo(3_111_506 + (22_000_000 - 3_111_506) * k);
    // bips are not eased on their own: they are the eased backlogs priced.
    expect(mid.bips).toEqual(bipsFor(target.definition, mid.backlogs));
    expect(mid.shares[0]).toBeGreaterThan(start.shares[0]);
    expect(mid.shares[0]).toBeLessThan(target.shares[0]);
    let v = mid;
    for (let i = 0; i < 600; i++) v = tweenValues(v, target, 16);
    expect(v).toEqual(target);
    expect(tweenValues(v, target, 16)).toBe(v);
  });

  it("snaps when there is nothing to ease from or the constraint set changed shape", () => {
    expect(tweenValues(null, target, 16)).toBe(target);
    const other = targetValues({ ...snapshot, constraints: snapshot.constraints.slice(0, 1) }, [], 0);
    expect(tweenValues(other, target, 16)).toBe(target);
  });

  it("snaps when a set is replaced by one of the same size, and keeps every frame's bips and shares consistent with its backlogs", () => {
    // The owner replaces the 24 h constraint with a 12 h one: same count, a
    // different definition, so nothing on screen is a valid origin to ease from.
    const replaced: LiveSnapshot = {
      ...snapshot,
      constraints: [snapshot.constraints[0], { ...snapshot.constraints[1], window: 43_200, backlog: 0, exponentBips: 0 }],
    };
    const before = targetValues(snapshot, [], 0);
    const after = targetValues(replaced, [], 0);
    expect(before.signature).not.toBe(after.signature);
    expect(tweenValues(before, after, 16)).toBe(after);
    // Within one definition the tween runs, and every frame's bips and shares
    // are those of that frame's backlogs, never a separate easing of their own.
    const start = targetValues({ ...replaced, constraints: [replaced.constraints[0], { ...replaced.constraints[1], backlog: 500_000_000_000 }] }, [], 0);
    let v = start;
    for (let i = 0; i < 40; i++) {
      v = tweenValues(v, after, 16);
      const expected = contributionsBips(after.definition.model === "constraints" ? after.definition.constraints.map((c, j) => ({ ...c, backlog: v.backlogs[j] })) : []);
      expect(v.bips).toEqual(expected);
      const total = expected.reduce((sum, b) => sum + b, 0);
      expect(v.shares).toEqual(expected.map((b) => (total > 0 ? b / total : 0)));
    }
  });

  it("honours a custom time constant", () => {
    const start = targetValues({ ...snapshot, baseFee: "0" }, [], 0);
    expect(tweenValues(start, target, 100, 100).baseFeeGwei).toBeCloseTo(0.399726 * (1 - Math.exp(-1)));
  });
});

describe("definitions", () => {
  it("carries the targets and windows, and separates a replacement set of the same size", () => {
    const definition = definitionOf(snapshot);
    expect(definition).toEqual({ model: "constraints", constraints: [{ target: 60_000_000, window: 15 }, { target: 40_000_000, window: 86_400 }] });
    expect(signatureOf(definition)).toBe("constraints:60000000/15,40000000/86400");
    // A different window with the same shape is a different definition.
    const replaced = definitionOf({ ...snapshot, constraints: [snapshot.constraints[0], { ...snapshot.constraints[1], window: 43_200 }] });
    expect(signatureOf(replaced)).not.toBe(signatureOf(definition));
    // The backlog is state, not definition: it never enters the signature.
    expect(signatureOf(definitionOf({ ...snapshot, constraints: snapshot.constraints.map((c) => ({ ...c, backlog: 1 })) }))).toBe(signatureOf(definition));
    const legacy = definitionOf({ ...snapshot, model: "legacy", constraints: [], legacy: { speedLimit: 7_000_000, inertia: 102, tolerance: 10, backlog: 90_000_000 } });
    expect(signatureOf(legacy)).toBe("legacy:7000000/102/10");
    expect(bipsFor(legacy, [90_000_000])).toEqual([280]);
    expect(bipsFor(legacy, [])).toEqual([0]);
    const unavailableLegacy = definitionOf({ ...snapshot, model: "legacy", constraints: [] });
    expect(unavailableLegacy).toEqual({ model: "legacy", legacy: null });
    expect(signatureOf(unavailableLegacy)).toBe("legacy:unavailable");
    expect(bipsFor(unavailableLegacy, [])).toEqual([]);
    expect(bipsFor(definition, [900_000_000])).toEqual([10_000, 0]);
  });

  it("keeps an unknown model unknown instead of reading it as an empty constraint set", () => {
    const unknown = { ...snapshot, model: "unknown" as const, constraints: [] };
    const definition = definitionOf(unknown);
    expect(definition).toEqual({ model: "unknown" });
    expect(signatureOf(definition)).toBe("unknown");
    expect(signatureOf(definition)).not.toBe(signatureOf(definitionOf({ ...snapshot, constraints: [] })));
    expect(bipsFor(definition, [1])).toEqual([]);
    const values = targetValues(unknown, [], 0);
    expect(values.definition).toEqual({ model: "unknown" });
    expect(values.backlogs).toEqual([]);
    expect(values.bips).toEqual([]);
  });
});

describe("createFrameStore", () => {
  it("publishes to subscribers and lets them leave", () => {
    const store = createFrameStore({ nowMs: 5 });
    expect(store.get()).toEqual({ blocks: [], places: new Map(), values: null, nowMs: 5 });
    const seen = vi.fn();
    const stop = store.subscribe(seen);
    const next = { blocks: [], places: NO_PLACES, values: null, nowMs: 6 };
    store.set(next);
    expect(store.get()).toBe(next);
    expect(seen).toHaveBeenCalledTimes(1);
    stop();
    store.set({ ...next, nowMs: 7 });
    expect(seen).toHaveBeenCalledTimes(1);
  });
});

describe("assignPlaces", () => {
  /** Blocks numbered from `first`, one per entry, at the given timestamps. */
  const ring = (first: number, ...ts: number[]) => ts.map((t, i) => ({ number: first + i, ts: t }));
  const placesOf = (blocks: readonly { number: number; ts: number }[], previous = NO_PLACES) => assignPlaces(previous, blocks);

  it("places a fresh ring exactly as placeBlocks does", () => {
    const blocks = ring(1, 4, 4, 5, 5, 5, 5);
    const places = placesOf(blocks);
    expect(blocks.map((b) => placeOf(places, b))).toEqual(placeBlocks(blocks));
  });

  it("leaves the blocks already in the newest second where they are when a third one lands", () => {
    // Two blocks in the second before, so the newest second is spread by two:
    // the first two land at 5 and 5.5. Recomputing from the counts would move
    // them to 5 and 5 + 1/3 the moment a third block arrived.
    const two = ring(1, 4, 4, 5, 5);
    const first = placesOf(two);
    expect(first.get(3)).toBe(5);
    expect(first.get(4)).toBe(5.5);
    const three = [...two, { number: 5, ts: 5 }];
    const second = placesOf(three, first);
    expect(second.get(3)).toBe(5);
    expect(second.get(4)).toBe(5.5);
    // The third block divides what is left of the second rather than spilling
    // out of it, so the order on the axis still follows the order of arrival.
    expect(second.get(5)).toBeCloseTo(5 + 2 / 3, 12);
    expect(second.get(5)).toBeLessThan(6);
    // Recomputing every fraction from the current counts, which is what the
    // charts did before the ring kept its own placement, moves them instead.
    expect(placeBlocks(three)).toEqual([4, 4.5, 5, 5 + 1 / 3, 5 + 2 / 3]);
    const four = placesOf([...three, { number: 6, ts: 5 }], second);
    expect([...four.keys()].map((n) => four.get(n))).toEqual([4, 4.5, 5, 5.5, 5 + 2 / 3, 5.75]);
  });

  it("keeps the survivors of the oldest second where they are when the ring evicts one", () => {
    const full = ring(1, 4, 4, 4, 5, 5);
    const before = placesOf(full);
    expect(before.get(2)).toBeCloseTo(4 + 1 / 3, 12);
    // The ring drops its oldest block and takes a new one at the head.
    const evicted = [...full.slice(1), { number: 6, ts: 5 }];
    const after = placesOf(evicted, before);
    expect(after.get(2)).toBeCloseTo(4 + 1 / 3, 12);
    expect(after.get(3)).toBeCloseTo(4 + 2 / 3, 12);
    // The evicted block loses its place with the ring rather than growing the map.
    expect(after.has(1)).toBe(false);
    expect(after.size).toBe(evicted.length);
  });

  it("hands back the same map when nothing entered or left, and empties with the ring", () => {
    const blocks = ring(1, 4, 5);
    const places = placesOf(blocks);
    expect(placesOf(blocks, places)).toBe(places);
    expect(assignPlaces(places, [])).toBe(NO_PLACES);
    expect(assignPlaces(NO_PLACES, [])).toBe(NO_PLACES);
    // A block the placement never saw falls back to its bare timestamp.
    expect(placeOf(NO_PLACES, { number: 9, ts: 7 })).toBe(7);
  });
});

describe("placeBlocks and liveNow", () => {
  const at = (...ts: number[]) => ts.map((t) => ({ ts: t }));
  it("spreads a complete second by its own count and a lone newest second by its count", () => {
    expect(placeBlocks([])).toEqual([]);
    expect(placeBlocks(at(5, 5, 5))).toEqual([5, 5 + 1 / 3, 5 + 2 / 3]);
    expect(placeBlocks(at(4, 4, 5, 5, 5, 5))).toEqual([4, 4.5, 5, 5.25, 5.5, 5.75]);
  });
  it("spreads the newest second by the rate of the second before it, so early blocks keep their place", () => {
    // Two blocks a second so far: the first block of the new second sits at
    // its start, the next at the half, whether or not more have arrived.
    expect(placeBlocks(at(4, 4, 5))).toEqual([4, 4.5, 5]);
    expect(placeBlocks(at(4, 4, 5, 5))).toEqual([4, 4.5, 5, 5.5]);
    // Overtaking the rate widens the spread only from that block on.
    expect(placeBlocks(at(4, 4, 5, 5, 5))).toEqual([4, 4.5, 5, 5 + 1 / 3, 5 + 2 / 3]);
    // An empty second between them is skipped when looking for the rate.
    expect(placeBlocks(at(3, 3, 5))).toEqual([3, 3.5, 5]);
  });
  it("puts now at the wall clock unless the newest block is already past it", () => {
    expect(liveNow(1_000_500, undefined)).toBe(1000.5);
    expect(liveNow(1_000_500, 999)).toBe(1000.5);
    expect(liveNow(1_000_500, 1000.9)).toBe(1000.9);
  });
});
