import { describe, expect, it } from "vitest";
import type { BlockPoint } from "@/types";
import { formatTipPrice, formatTokenAmount, hourLabel, roundCountdown, shareOf, TIP_BAR_S, TIP_WINDOW_S, tipBars, tipOverBase, tokenAmountNumber } from "./pga";

function block(ts: number, activity: BlockPoint["activity"]): BlockPoint {
  return { number: ts, ts, gasUsed: 1, baseFee: "1", predictedBaseFee: null, backlogs: [], constraintBips: null, exponentBips: 0, minBaseFee: null, anchored: false, activity };
}

describe("tipBars", () => {
  it("sums tips by bar, ending with the newest block", () => {
    const bars = tipBars([
      block(1_000, { txs: 9, failed: 0, tipped: 9, tipsWei: "1000000000000", tipMax: "9" }), // outside the window
      block(1_198, { txs: 3, failed: 0, tipped: 1, tipsWei: "2000000000000", tipMax: "40" }),
      block(1_200, { txs: 2, failed: 0, tipped: 1, tipsWei: "1000000000000", tipMax: "7" }),
      block(1_201, { txs: 1, failed: 0, tipped: 1, tipsWei: "500000000000", tipMax: "30" }),
      block(1_201, null),
    ]);
    expect(bars).toHaveLength(TIP_WINDOW_S / TIP_BAR_S);
    expect(bars.at(-1)).toEqual({ x: 0, tips: 1.5, txs: 3, tipped: 2, max: "30" });
    expect(bars.at(-2)).toEqual({ x: -2, tips: 2, txs: 3, tipped: 1, max: "40" });
    expect(bars.slice(0, -2).every((b) => b.tips === 0 && b.txs === 0)).toBe(true);
  });

  it("has nothing to draw without blocks", () => {
    expect(tipBars([])).toEqual([]);
  });
});

describe("formatting", () => {
  it("quotes dust tips in wei and the rest in gwei", () => {
    expect(formatTipPrice("10")).toBe("10 wei");
    expect(formatTipPrice("99328")).toBe("99,328 wei");
    expect(formatTipPrice("811008")).toBe("0.000811 gwei");
    expect(formatTipPrice("1000000000")).toBe("1 gwei");
  });

  it("compares a tip with the base fee", () => {
    expect(tipOverBase("800000", "20000000")).toBe("+4.0%");
    expect(tipOverBase("10", "20000000")).toBe("<+0.1%");
    expect(tipOverBase("0", "20000000")).toBe("+0.0%");
    expect(tipOverBase("1800000000", "20000000")).toBe("90x");
    expect(tipOverBase("10", "0")).toBe("n/a");
  });

  it("takes shares of counts and of wei", () => {
    expect(shareOf(1, 4)).toBe("25.0%");
    expect(shareOf("5", "10")).toBe("50.0%");
    expect(shareOf(0, 0)).toBe("n/a");
  });

  it("says how long the hour really is", () => {
    expect(hourLabel("2026-12-17T18:00:00Z", "2026-12-17T18:59:30Z")).toBe("last hour");
    expect(hourLabel("2026-12-17T18:50:00Z", "2026-12-17T19:02:10Z")).toBe("last 12 min");
    expect(hourLabel("2026-12-17T19:02:00Z", "2026-12-17T19:02:10Z")).toBe("last 1 min");
    expect(hourLabel(null, "2026-12-17T19:02:10Z")).toBe("last hour");
  });

  it("counts a round down and stops at its end", () => {
    const end = "2026-12-17T20:00:00Z";
    expect(roundCountdown(end, Date.parse("2026-12-17T19:47:55Z"))).toBe("12:05");
    expect(roundCountdown(end, Date.parse("2026-12-17T17:59:59Z"))).toBe("2:00:01");
    expect(roundCountdown(end, Date.parse("2026-12-17T20:00:01Z"))).toBeNull();
    expect(roundCountdown("nonsense", 0)).toBeNull();
  });

  it("scales a token amount", () => {
    expect(formatTokenAmount("71400000000000000", 18)).toBe("0.0714");
    expect(formatTokenAmount("22355000000", 6)).toBe("22,355");
    expect(tokenAmountNumber("71400000000000000", 18)).toBeCloseTo(0.0714, 12);
    expect(tokenAmountNumber("1500000000000000000000", 18)).toBe(1500);
  });
});
