// Transactions and tips for the mock world, derived from each block's gas so every view of a block agrees.

import { isTimeWindow, parseTimeWindow } from "@/lib/timeWindow";
import type { Activity, ActivityRange, ActivitySeries, ActivityWindow, BlockActivity, BlockPoint, FastFeed, FastFeedSeries, NamedRange, RoundPoint, TicketSale } from "@/types";

const TX_GAS = 45_000;
const HOUR_S = 3_600;

/** What a block's transactions did. `roll` is uniform in [0, 1), fixed per block. */
export function mockBlockActivity(gasUsed: number, roll: number): BlockActivity {
  const txs = Math.max(0, Math.round(gasUsed / TX_GAS));
  const tipped = Math.round(txs * roll * 0.7);
  // Cubed, so most tips are small and a few are large.
  const tipMax = tipped === 0 ? 0n : BigInt(Math.round(1_000 + roll ** 3 * 50_000_000));
  return { txs, failed: Math.round(txs * 0.06), tipped, tipsWei: ((tipMax * BigInt(tipped * TX_GAS)) / 4n).toString(), tipMax: tipMax.toString() };
}

function windowOf(blocks: BlockPoint[], scale: number): ActivityWindow {
  let [txs, failed, tipped] = [0, 0, 0];
  let [tips, fees, max] = [0n, 0n, 0n];
  for (const b of blocks) {
    const a = b.activity;
    if (!a) continue;
    txs += a.txs;
    failed += a.failed;
    tipped += a.tipped;
    tips += BigInt(a.tipsWei);
    fees += BigInt(b.gasUsed) * BigInt(b.baseFee) + BigInt(a.tipsWei);
    if (BigInt(a.tipMax) > max) max = BigInt(a.tipMax);
  }
  const n = (v: number) => Math.round(v * scale);
  const wei = (v: bigint) => (v * BigInt(Math.round(scale))).toString();
  const at = (percent: bigint) => ((max * percent) / 100n).toString();
  return {
    txs: n(txs), failed: n(failed), tipped: n(tipped), tippedFailed: n(tipped * 0.03), creates: n(txs * 0.01),
    senders: n(txs * 0.4), tippers: n(tipped * 0.3),
    feesWei: wei(fees), tipsWei: wei(tips), failedTipsWei: wei(tips / 50n), swapTipsWei: wei((tips * 3n) / 5n),
    tipPrice: tipped === 0 ? null : { p25: at(1n), p50: at(4n), p75: at(15n), p90: at(40n), p99: at(90n), max: max.toString() },
    medianTipWei: tipped === 0 ? null : (tips / BigInt(tipped) / 2n).toString(),
    medianFeeWei: txs === 0 ? null : (fees / BigInt(txs) / 2n).toString(),
  };
}

/** The activity of the 60 s up to `head`, and an hour that looks like sixty of them. */
export function mockActivity(blocks: BlockPoint[], head: BlockPoint): Activity {
  const recent = blocks.filter((b) => b.ts > head.ts - 60 && b.number <= head.number);
  const hour = windowOf(recent, 60);
  const part = (percent: bigint) => ((BigInt(hour.tipsWei) * percent) / 100n).toString();
  return {
    collectTips: true, minute: windowOf(recent, 1), hour, hourSince: new Date((head.ts - HOUR_S) * 1000).toISOString(),
    topContracts: hour.tipped === 0 ? [] : [
      { address: "0x65050a9b7e5075a2ba5ced7b1b64ee66262c40dc", txs: Math.round(hour.txs * 0.2), tipped: Math.round(hour.tipped * 0.3), gasUsed: 5_000_000, tipsWei: part(34n) },
      { address: "0x6403c066a87ea3786b598646e7be65ffb5891902", txs: Math.round(hour.txs * 0.1), tipped: Math.round(hour.tipped * 0.1), gasUsed: 3_000_000, tipsWei: part(12n) },
      { address: null, txs: hour.creates, tipped: Math.round(hour.creates / 2), gasUsed: 1_000_000, tipsWei: part(2n) },
    ],
  };
}

const FEED = { target: 25, max: 200, fraction: 84, minPrice: 7e14, buyers: 14, decimals: 18, token: "WETH" } as const;

/** Tickets sold above target before a round. A closed form, so every view of a round agrees without replaying the ones before. */
const feedExcess = (round: number) => Math.round(60 + 30 * Math.sin(round / 9) + 8 * Math.sin(round * 1.7));
const feedPrice = (excess: number) => BigInt(Math.round(FEED.minPrice * Math.exp(Math.max(0, excess) / FEED.fraction))).toString();
const feedSold = (round: number) => Math.max(1, feedExcess(round + 1) - feedExcess(round) + FEED.target);
const feedBuyer = (i: number) => `0x${(0xa11ce + i * 7919).toString(16).padStart(40, "0")}`;
const feedRound = (now: number) => Math.floor(now / HOUR_S);

/** The k-th sale of a round: one ticket each, most of them in its first minutes. */
function feedSale(round: number, k: number): TicketSale {
  const at = round * HOUR_S + Math.min(HOUR_S - 1, k < 18 ? k * 11 : 200 + (k - 18) * 240);
  return { at: new Date(at * 1000).toISOString(), txHash: `0x${(round * 1000 + k).toString(16).padStart(64, "0")}`, logIndex: k, buyer: feedBuyer((k * 5) % FEED.buyers), round, price: feedPrice(feedExcess(round)), tickets: 1, wanted: k === 20 ? 3 : 1 };
}

/** Sales up to `now`, newest first. */
function feedSales(now: number, limit: number): TicketSale[] {
  const out: TicketSale[] = [];
  for (let round = feedRound(now); out.length < limit; round--) {
    for (let k = feedSold(round) - 1; k >= 0 && out.length < limit; k--) {
      const sale = feedSale(round, k);
      if (Date.parse(sale.at) <= now * 1000) out.push(sale);
    }
  }
  return out;
}

const soldBy = (round: number, now: number) => Array.from({ length: feedSold(round) }, (_, k) => feedSale(round, k)).filter((s) => Date.parse(s.at) <= now * 1000).length;

export function mockFastFeed(now: number): FastFeed {
  const round = feedRound(now);
  const sold = soldBy(round, now);
  const price = feedPrice(feedExcess(round));
  const next = (n: number) => feedPrice(feedExcess(round) + n - FEED.target);
  return {
    contract: "0x4f3de96fc38e98df5ebfa626b0eae67a4b491655", token: FEED.token, decimals: FEED.decimals, round,
    roundEndAt: new Date((round + 1) * HOUR_S * 1000).toISOString(), roundSeconds: HOUR_S, price,
    roundSold: sold, roundTarget: FEED.target, roundMax: FEED.max,
    holdersEndAt: new Date((round * HOUR_S + HOUR_S / 2) * 1000).toISOString(), nextPrice: next(sold), nextPriceMax: next(FEED.max), updateQueued: false,
    active: { tickets: feedSold(round - 1), buyers: FEED.buyers }, recent: feedSales(now, 4),
    totals: { tickets: 3_000 + sold, buyers: FEED.buyers, revenue: (BigInt(price) * BigInt(3_000 + sold)).toString(), dayRevenue: (BigInt(price) * BigInt(600)).toString() },
  };
}

const FEED_MAX_POINTS = 720;

/** Ticket rounds over a range, as the api folds them. */
export function mockFastFeedSeries(range: ActivityRange, now: number): FastFeedSeries {
  const current = feedRound(now);
  const window = parseTimeWindow(range);
  // A selection is every round it touches; a range reaches back to 24 of them.
  const last = window === null ? current : Math.min(current, feedRound(window.to - 1));
  const wantedRounds = window === null ? Math.floor(RANGE_STEPS[range as NamedRange][0] / HOUR_S) + 1 : last - feedRound(window.from) + 1;
  const first = last - (window === null ? Math.max(24, wantedRounds) : wantedRounds) + 1;
  const fold = Math.floor((last - first) / FEED_MAX_POINTS) + 1;
  const points: RoundPoint[] = [];
  const spent = new Map<string, { tickets: number; spent: bigint }>();
  for (let round = first; round <= last; round += fold) {
    const members = Array.from({ length: Math.min(fold, last - round + 1) }, (_, i) => round + i);
    const prices = members.map((r) => BigInt(feedPrice(feedExcess(r))));
    const sold = members.map((r) => (r === current ? soldBy(r, now) : feedSold(r)));
    members.forEach((r, i) => {
      for (let k = 0; k < sold[i]; k++) {
        const b = spent.get(feedSale(r, k).buyer) ?? { tickets: 0, spent: 0n };
        spent.set(feedSale(r, k).buyer, { tickets: b.tickets + 1, spent: b.spent + prices[i] });
      }
    });
    const tickets = sold.reduce((a, b) => a + b, 0);
    const [low, high] = prices.reduce(([lo, hi], p) => [p < lo ? p : lo, p > hi ? p : hi], [prices[0], prices[0]]);
    points.push({
      round, rounds: members.length, t: round * HOUR_S, tickets, buyers: sold.reduce((a, b) => a + Math.min(b, FEED.buyers), 0), renewed: Math.floor(tickets * 0.8),
      priceMin: tickets === 0 ? null : low.toString(), priceMax: tickets === 0 ? null : high.toString(), revenue: prices.reduce((sum, p, i) => sum + p * BigInt(sold[i]), 0n).toString(),
    });
  }
  const sum = (key: "tickets" | "renewed") => points.reduce((n, p) => n + p[key], 0);
  const rounds = last - first + 1;
  return {
    range: window === null ? (range as NamedRange) : "custom",
    fastFeed: {
      token: FEED.token, decimals: FEED.decimals, firstRound: first, lastRound: last, roundSeconds: HOUR_S, extended: window === null && wantedRounds < 24, points,
      total: { rounds, tickets: sum("tickets"), renewed: sum("renewed"), revenue: points.reduce((n, p) => n + BigInt(p.revenue), 0n).toString(), buyers: spent.size, newBuyers: 3, wanted: sum("tickets") + 2 * rounds, keys: spent.size + 4 },
      topBuyers: [...spent].map(([address, b]) => ({ address, tickets: b.tickets, rounds, spent: b.spent.toString(), lastRound: last })).sort((a, b) => b.tickets - a.tickets).slice(0, 10),
      seatCosts: [24, 168, 720].map((n) => ({ seconds: n * HOUR_S, rounds: n, priced: n, cost: Array.from({ length: n }, (_, i) => BigInt(feedPrice(feedExcess(current - 1 - i)))).reduce((a, b) => a + b, 0n).toString() })),
      recent: feedSales(now, 20),
    },
  };
}

const RANGE_STEPS: Record<NamedRange, [duration: number, step: number, resolution: string]> = {
  "1h": [HOUR_S, 60, "1m"],
  "24h": [24 * HOUR_S, 900, "15m"],
  "7d": [7 * 24 * HOUR_S, HOUR_S, "1h"],
  "30d": [30 * 24 * HOUR_S, 6 * HOUR_S, "1h"],
  "90d": [90 * 24 * HOUR_S, 24 * HOUR_S, "1h"],
  all: [120 * 24 * HOUR_S, 24 * HOUR_S, "1h"],
};

/** A step's activity, from a block's worth scaled up. `roll` is uniform in [0, 1). */
function stepWindow(step: number, roll: number): ActivityWindow {
  const block: BlockPoint = { number: 0, ts: 0, gasUsed: 4_000_000, baseFee: "20000000", activity: mockBlockActivity(4_000_000, roll) } as BlockPoint;
  return windowOf([block], step / 4);
}

/** [start, end) of a request, its step and the resolution it is read at. A selection widens to whole steps. */
function askedSteps(range: ActivityRange, now: number): { start: number; end: number; step: number; resolution: string } {
  const window = parseTimeWindow(range);
  if (window === null) {
    const [duration, step, resolution] = RANGE_STEPS[range as NamedRange];
    return { start: Math.floor((now - duration) / step) * step, end: now + 1, step, resolution };
  }
  const span = window.to - window.from;
  const [, step, resolution] = RANGE_STEPS[span <= 2 * HOUR_S ? "1h" : span <= 48 * HOUR_S ? "24h" : span <= 14 * 24 * HOUR_S ? "7d" : span <= 60 * 24 * HOUR_S ? "30d" : "90d"];
  return { start: Math.floor(window.from / step) * step, end: Math.min(now + 1, Math.ceil(window.to / step) * step), step, resolution };
}

/**
 * The activity history of a range, as the api merges it. The oldest twelfth of the longest ranges is
 * unknown, the way history stored before receipts were aggregated reads until it is backfilled.
 */
export function mockActivitySeries(range: ActivityRange, now: number, roll: (i: number) => number): ActivitySeries {
  const { start, end, step, resolution } = askedSteps(range, now);
  const duration = end - start;
  const points: ActivitySeries["points"] = [];
  const unknownBefore = duration >= 30 * 24 * HOUR_S ? start + duration / 12 : start;
  let [blocks, knownBlocks] = [0, 0];
  for (let t = start; t < end; t += step) {
    const n = step * 4;
    blocks += n;
    if (t < unknownBefore) {
      points.push({ t, blocks: n, activity: null });
      continue;
    }
    knownBlocks += n;
    points.push({ t, blocks: n, activity: stepWindow(step, roll(t / step)) });
  }
  const latest = knownBlocks === 0 ? null : stepWindow(knownBlocks / 4, roll(0));
  const feed = mockFastFeed(now);
  const sales = points.filter((_, i) => i % 3 === 0).map((p) => ({
    t: p.t, tickets: 1 + Math.floor(roll(p.t) * 20), buyers: 1 + Math.floor(roll(p.t + 1) * 5),
    revenue: (BigInt(feed.price) * 3n).toString(), priceMin: feed.price, priceMax: (BigInt(feed.price) + 1_000_000_000_000n).toString(),
  }));
  return {
    range: isTimeWindow(range) ? "custom" : (range as NamedRange), resolution, step, start, end, points, blocks, knownBlocks,
    total: latest,
    topContracts: latest === null || latest.tipped === 0 ? [] : [
      { address: "0x65050a9b7e5075a2ba5ced7b1b64ee66262c40dc", txs: Math.round(latest.txs * 0.2), tipped: Math.round(latest.tipped * 0.3), gasUsed: 5_000_000, tipsWei: ((BigInt(latest.tipsWei) * 34n) / 100n).toString() },
    ],
    fastFeed: { token: feed.token, decimals: feed.decimals, points: sales },
  };
}
