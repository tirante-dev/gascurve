import { describe, expect, it } from "vitest";
import type { FastFeed, FastFeedHistory, TicketSale } from "@/types";
import { historyPhrase, mergeSales, pricedSeats, priceMove, roundAxis, roundRows, salePhase } from "./fastFeed";
import { mockFastFeed, mockFastFeedSeries } from "./mock/activity";

const now = 1_797_534_000;

describe("roundRows", () => {
  it("averages folded rounds, and leaves the price of a round without a sale unknown", () => {
    const history = {
      decimals: 6,
      points: [
        { round: 4, rounds: 2, t: 10, tickets: 30, buyers: 10, renewed: 15, priceMin: "17000000", priceMax: "18500000", revenue: "1" },
        { round: 6, rounds: 1, t: 20, tickets: 0, buyers: 0, renewed: 0, priceMin: null, priceMax: null, revenue: "0" },
      ],
    } as unknown as FastFeedHistory;
    expect(roundRows(history)).toEqual([
      { t: 10, round: 4, rounds: 2, tickets: 15, buyers: 5, renewed: 0.5, priceMin: 17, priceMax: 18.5 },
      { t: 20, round: 6, rounds: 1, tickets: 0, buyers: 0, renewed: null, priceMin: null, priceMax: null },
    ]);
  });
});

describe("historyPhrase", () => {
  it("names the range, or the rounds it had to reach back for", () => {
    expect(historyPhrase("1h", mockFastFeedSeries("1h", now).fastFeed!)).toBe("last 24 rounds");
    expect(historyPhrase("7d", mockFastFeedSeries("7d", now).fastFeed!)).toBe("last 7 days");
  });
});

describe("a selection of rounds", () => {
  const hour = 3600;
  const start = Math.floor(now / hour) * hour;

  it("covers every round it touches, up to its end, and says which", () => {
    const { range, fastFeed } = mockFastFeedSeries(`${start - 5 * hour + 60}..${start - 3 * hour}`, now);
    expect(range).toBe("custom");
    expect(fastFeed!.points.map((p) => p.t)).toEqual([start - 5 * hour, start - 4 * hour]);
    expect(fastFeed!.extended).toBe(false);
    const [first, last] = [fastFeed!.firstRound, fastFeed!.lastRound].map((n) => n.toLocaleString("en-US"));
    expect(historyPhrase("custom", fastFeed!)).toBe(`rounds ${first} to ${last}`);
    expect(historyPhrase("custom", { ...fastFeed!, lastRound: fastFeed!.firstRound })).toBe(`round ${first}`);
  });

  it("is dragged over the bars, which are centred on the start of their round", () => {
    const rows = roundRows(mockFastFeedSeries(`${start - 3 * hour}..${start}`, now).fastFeed!);
    const { axis, selects } = roundAxis(rows, hour)!;
    expect(axis).toEqual([start - 3.5 * hour, start]);
    expect(selects).toEqual([start - 3 * hour, start + 0.5 * hour]);
    expect(roundAxis([], hour)).toBeNull();
  });
});

describe("salePhase", () => {
  const at = (s: number) => new Date(s * 1000).toISOString();
  const feed = { roundEndAt: at(3600), holdersEndAt: at(1800) } as FastFeed;
  it("counts down to the open sale, then says nothing once the round is over", () => {
    expect(salePhase(feed, 1_700_000)).toEqual({ phase: "holders", left: "01:40" });
    expect(salePhase(feed, 1_800_000)).toEqual({ phase: "open" });
    expect(salePhase(feed, 3_601_000)).toBeNull();
    expect(salePhase({ ...feed, holdersEndAt: undefined }, 0)).toBeNull();
  });
});

describe("priceMove", () => {
  it("signs the change and does not dress up rounding as one", () => {
    expect(priceMove("105", "100")).toBe("+5.0%");
    expect(priceMove("90", "100")).toBe("-10.0%");
    expect(priceMove("100000", "100001")).toBe("no change");
    expect(priceMove("1", "0")).toBe("n/a");
  });
});

describe("mergeSales", () => {
  it("puts live sales first, once each, telling apart two sales of one transaction", () => {
    const sale = (txHash: string, logIndex: number) => ({ txHash, logIndex }) as TicketSale;
    expect(mergeSales([sale("b", 1)], [sale("b", 1), sale("b", 2), sale("a", 1)], 3)).toEqual([sale("b", 1), sale("b", 2), sale("a", 1)]);
    expect(mergeSales([sale("b", 1)], [sale("a", 1)], 1)).toHaveLength(1);
  });
});

describe("pricedSeats", () => {
  it("drops a window whose rounds mostly had no price", () => {
    const seat = (priced: number) => ({ seconds: 1, rounds: 10, priced, cost: "1" });
    expect(pricedSeats([seat(10), seat(9), seat(8), { ...seat(0), rounds: 0 }]).map((s) => s.priced)).toEqual([10, 9]);
  });
});

describe("the mock sale", () => {
  it("agrees with itself between the live round and the history", () => {
    const live = mockFastFeed(now + 1_500);
    const { fastFeed } = mockFastFeedSeries("24h", now + 1_500);
    const last = fastFeed!.points[fastFeed!.points.length - 1];
    expect(last.round).toBe(live.round);
    expect(last.tickets).toBe(live.roundSold);
    expect(last.priceMax).toBe(live.price);
    expect(fastFeed!.recent.slice(0, 4)).toEqual(live.recent);
    expect(mockFastFeedSeries("all", now).fastFeed!.points.length).toBeLessThanOrEqual(720);
  });
});
