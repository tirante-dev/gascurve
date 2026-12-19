import { describe, expect, it } from "vitest";
import { MOCK_NETWORKS } from "@/lib/mock/defs";
import { MockWorld } from "@/lib/mock/world";
import type { ActivitySeries, ActivityWindow } from "@/types";
import { coverageNote, feedRows, feedTotals, hasTipPrices, timeTicks, tipRows, tokenNumber } from "./pgaHistory";

const now = 1_797_534_000;
const world = new MockWorld(MOCK_NETWORKS[0], now);

const window: ActivityWindow = {
  txs: 10, failed: 1, tipped: 4, tippedFailed: 0, creates: 0, senders: 5, tippers: 2,
  feesWei: "1000", tipsWei: "2000000000000000000", failedTipsWei: "0", swapTipsWei: "0",
  tipPrice: { p25: "1", p50: "2000000000", p75: "3", p90: "5000000000", p99: "6", max: "7" }, medianTipWei: null, medianFeeWei: null,
};

const series = (over: Partial<ActivitySeries> = {}): ActivitySeries => ({
  range: "7d", resolution: "1h", step: 3600, start: 0, end: 7200, points: [], total: null, blocks: 0, knownBlocks: 0, topContracts: [], fastFeed: null, ...over,
});

describe("tipRows", () => {
  const unknown = { tips: null, p50: null, p90: null, p50Wei: null, p90Wei: null, tipped: null, txs: null, tippedTxs: null };

  it("reads each step in ETH and gwei, and an unknown step as a break", () => {
    const rows = tipRows(series({ points: [{ t: 0, blocks: 3, activity: window }, { t: 3600, blocks: 3, activity: null }] }));
    expect(rows[0]).toEqual({ t: 0, blocks: 3, tips: 2, p50: 2, p90: 5, p50Wei: "2000000000", p90Wei: "5000000000", tipped: 0.4, txs: 10, tippedTxs: 4 });
    expect(rows[1]).toEqual({ t: 3600, blocks: 3, ...unknown });
    expect(hasTipPrices(rows)).toBe(true);
  });

  it("breaks at a step the api has nothing for, rather than bridging it", () => {
    const rows = tipRows(series({ end: 10_800, points: [{ t: 0, blocks: 3, activity: window }, { t: 7200, blocks: 3, activity: window }] }));
    expect(rows.map((r) => r.t)).toEqual([0, 3600, 7200]);
    expect(rows[1]).toEqual({ t: 3600, blocks: 0, ...unknown });
    expect(hasTipPrices([rows[1]])).toBe(false);
  });

  it("has no tip price where nobody tipped, and no share of no transactions", () => {
    const quiet = { ...window, txs: 0, tipped: 0, tipsWei: "0", tipPrice: null };
    const [row] = tipRows(series({ end: 3600, points: [{ t: 0, blocks: 1, activity: quiet }] }));
    expect(row.p50).toBeNull();
    expect(row.p90).toBeNull();
    expect(row.tipped).toBe(0);
  });
});

describe("Fast Feed rows", () => {
  const feed = { token: "USDG", decimals: 6, points: [{ t: 0, tickets: 3, buyers: 2, revenue: "53000000", priceMin: "17000000", priceMax: "19500000" }, { t: 1, tickets: 1, buyers: 1, revenue: "21000000", priceMin: "21000000", priceMax: "21000000" }] };

  it("converts token amounts to whole tokens for drawing", () => {
    const rows = feedRows(feed, 0, 3, 1);
    expect(rows[0]).toEqual({ t: 0, tickets: 3, buyers: 2, priceMin: 17, priceMax: 19.5, revenue: 53 });
    expect(rows[2]).toEqual({ t: 2, tickets: 0, buyers: 0, priceMin: null, priceMax: null, revenue: 0 });
    expect(rows).toHaveLength(3);
    expect(tokenNumber("1500000000000000000", 18)).toBe(1.5);
  });

  it("sums revenue exactly", () => {
    expect(feedTotals(feed)).toEqual({ revenue: "74000000", tickets: 4 });
    expect(feedTotals({ ...feed, points: [] })).toEqual({ revenue: "0", tickets: 0 });
  });
});

describe("coverageNote", () => {
  it("says nothing of a whole range, and how much a partial one covers", () => {
    expect(coverageNote(series())).toBeNull();
    expect(coverageNote(series({ blocks: 10, knownBlocks: 10 }))).toBeNull();
    expect(coverageNote(series({ blocks: 10, knownBlocks: 5 }))).toMatch(/50\.0% of the blocks/);
    expect(coverageNote(series({ blocks: 10, knownBlocks: 0 }))).toMatch(/backfilled newest first/);
  });

  it("matches the mock world's partial long ranges", () => {
    const long = world.activitySeries("90d", now);
    expect(long.knownBlocks).toBeLessThan(long.blocks);
    expect(coverageNote(long)).not.toBeNull();
    expect(coverageNote(world.activitySeries("24h", now))).toBeNull();
  });
});

describe("timeTicks", () => {
  const local = (...args: [number, number, number, number?, number?]) => new Date(...args).getTime() / 1000;
  const hours = (ticks: number[]) => ticks.map((t) => new Date(t * 1000).getHours());

  it("picks the finest round step that keeps to six ticks", () => {
    const from = local(2026, 11, 18, 10, 7);
    expect(timeTicks(from, from + 3_600)).toEqual([local(2026, 11, 18, 10, 15), local(2026, 11, 18, 10, 30), local(2026, 11, 18, 10, 45), local(2026, 11, 18, 11)]);
    expect(hours(timeTicks(from, from + 86_401))).toEqual([12, 18, 0, 6]);
  });

  it("gives a week a tick every other day, on the same dates whenever it starts", () => {
    const from = local(2026, 11, 11, 9);
    const ticks = timeTicks(from, from + 7 * 86_400 + 1);
    expect(ticks.length).toBeGreaterThanOrEqual(3);
    expect(new Set(hours(ticks))).toEqual(new Set([0]));
    expect(ticks.map((t) => new Date(t * 1000).getDate())).toEqual([13, 15, 17]);
    expect(timeTicks(from + 86_400, from + 8 * 86_400 + 1).slice(0, 3)).toEqual(ticks);
  });

  it("keeps day ticks on local midnight across a daylight saving change", () => {
    const from = local(2026, 9, 20);
    const month = timeTicks(from, from + 30 * 86_400 + 1);
    expect(month.length).toBeGreaterThanOrEqual(4);
    expect(new Set(hours(month))).toEqual(new Set([0]));
    const quarter = timeTicks(local(2026, 8, 1), local(2026, 10, 30));
    expect(new Set(hours(quarter))).toEqual(new Set([0]));
    expect(hours(timeTicks(local(2026, 10, 1), local(2026, 10, 2)))).toEqual([0, 6, 12, 18, 0]);
  });

  it("falls back to the widest step for a very long span", () => {
    expect(timeTicks(0, 10_000 * 86_400).length).toBeGreaterThan(6);
  });
});
