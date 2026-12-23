import { render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { MOCK_NETWORKS } from "@/lib/mock/defs";
import { MockWorld } from "@/lib/mock/world";
import { createFrameStore } from "@/lib/smoothing";
import type { Activity, LiveSnapshot } from "@/types";
import { FeeGauge, tipDial } from "./FeeGauge";
import { gaugeTip, medianTransactionTip, OverviewPage } from "./OverviewPage";

vi.mock("recharts", async (importOriginal) => {
  const original = await importOriginal<typeof import("recharts")>();
  return { ...original, ResponsiveContainer: ({ children }: { children: React.ReactNode }) => <div style={{ width: 400, height: 100 }}>{children}</div> };
});

const now = 1_797_534_000;
const snapshot = new MockWorld(MOCK_NETWORKS[0], now).snapshot(now);
const activity = snapshot.activity!;
const minute = activity.minute!;

const shell = vi.hoisted(() => ({ snapshot: null as LiveSnapshot | null }));
vi.mock("./NetworkShell", async (importOriginal) => ({
  ...(await importOriginal<typeof import("./NetworkShell")>()),
  useNetworkShell: () => ({
    name: "robinhood",
    displayName: "Robinhood Chain",
    smooth: { display: shell.snapshot, frame: createFrameStore({ nowMs: now * 1000 }), resyncing: false },
    snapshot: shell.snapshot,
    status: "open",
    range: "live",
    series: { data: null, loading: false, error: null, updatedAt: null, refresh: () => undefined },
    model: "constraints",
    actions: [{ block: 42, at: "2026-09-06T07:20:00Z", txHash: "0x1", method: "setMinimumL2BaseFee", selector: "0x", args: {} }],
  }),
}));

describe("gaugeTip", () => {
  it("adds the median and 90th percentile tip, and says why there is none when there is none", () => {
    expect(gaugeTip(undefined)).toBeUndefined();
    expect(gaugeTip(null)?.note).toMatch(/first minute/);
    expect(gaugeTip({ ...activity, minute: null })?.note).toMatch(/first minute/);
    expect(gaugeTip({ ...activity, collectTips: false })?.note).toMatch(/does not collect tips/);
    expect(gaugeTip({ ...activity, minute: { ...minute, tipPrice: null } } as Activity)?.note).toMatch(/nobody tipped/);
    const price = { p25: "1", p50: "2000000", p75: "3", p90: "5000000", p99: "6", max: "7" };
    // Every transaction tipped: the median transaction is the median tipper.
    const tip = gaugeTip({ ...activity, minute: { ...minute, txs: 10, tipped: 10, tipPrice: price } }, "20000000");
    expect(tip).toEqual({ medianWei: "2000000", p90Wei: "5000000", note: "", floorWei: "20000000" });
  });

  it("never quotes a tipper's price as the going rate when most transactions tip nothing", () => {
    const price = { p25: "1", p50: "2", p75: "3", p90: "4", p99: "5", max: "6" };
    const one = { ...minute, txs: 100, tipped: 1, tipPrice: price };
    expect(medianTransactionTip(one)).toBeNull();
    const tip = gaugeTip({ ...activity, minute: one });
    expect(tip?.medianWei).toBeNull();
    expect(tip?.p90Wei).toBe("4");
    expect(tip?.note).toMatch(/1\.0% of transactions tipped, so the median one paid none/);
    expect(medianTransactionTip({ ...one, tipped: 50 })).toBeNull();
    // 80% tip: the median transaction is the tippers' 37.5th percentile, nearest served p25.
    expect(medianTransactionTip({ ...one, tipped: 80 })).toBe("1");
    // 95% tip: their 47th percentile, p50.
    expect(medianTransactionTip({ ...one, tipped: 95 })).toBe("2");
    expect(medianTransactionTip({ ...one, txs: 0, tipped: 0 })).toBeNull();
  });
});

describe("tipDial", () => {
  it("places the base fee, the whole price and the 90th percentile in order along the dial", () => {
    const dial = tipDial(0.2, 10, { medianWei: "100000000", p90Wei: "300000000", note: "" });
    expect(dial.totalGwei).toBeCloseTo(0.3);
    expect(dial.totalMultiple).toBeCloseTo(15);
    expect(dial.basePosition).toBeCloseTo(0.5);
    expect(dial.totalPosition).toBeGreaterThan(dial.basePosition);
    expect(dial.p90Position!).toBeGreaterThan(dial.totalPosition);
  });

  it("draws no tip where there is none, and no ratio from a zero base fee", () => {
    expect(tipDial(0.2, 10, { medianWei: null, p90Wei: null, note: "" })).toMatchObject({ totalGwei: 0.2, p90Position: null });
    expect(tipDial(0, 10, { medianWei: "100", p90Wei: null, note: "" }).totalMultiple).toBe(10);
  });

  it("places the tip by the floor when the multiplier has rounded to nothing", () => {
    // A floor raised to 1 gwei past a 0.5 gwei base fee: zero bips, but a 10 gwei tip is still 10.5 floors.
    const dial = tipDial(0.5, 0, { medianWei: "10000000000", p90Wei: null, note: "", floorWei: "1000000000" });
    expect(dial.totalMultiple).toBeCloseTo(10.5);
    expect(dial.totalPosition).toBeGreaterThan(dial.basePosition);
  });
});

describe("FeeGauge with a tip", () => {
  it("reads the whole price, splits it, and lights the tip after the base fee", () => {
    const { container } = render(<FeeGauge baseFeeGwei={0.2} floorGwei="0.02" multiplier={10} exponent={2.3} tip={{ medianWei: "100000000", p90Wei: "300000000", note: "" }} />);
    expect(screen.getByText("Gas price now")).toBeInTheDocument();
    expect(screen.getByTestId("fee-gauge-split")).toHaveTextContent("median tip");
    expect(container.querySelector('[data-pressure="tip"]')).not.toBeNull();
    expect(container.querySelector('[data-pressure="tip-p90"]')).not.toBeNull();
  });

  it("says why the price is the base fee alone", () => {
    render(<FeeGauge baseFeeGwei={0.2} floorGwei="0.02" multiplier={10} exponent={2.3} tip={{ medianWei: null, p90Wei: null, note: "Base fee only: nobody tipped in the last 60 s." }} />);
    expect(screen.getByTestId("fee-gauge-split")).toHaveTextContent("nobody tipped");
  });
});

describe("OverviewPage", () => {
  it("waits for the first sample", () => {
    shell.snapshot = null;
    render(<OverviewPage />);
    expect(screen.getByText("Waiting for the first sample.")).toBeInTheDocument();
  });

  it("leads with the whole price and opens every drill-down from a tile", () => {
    shell.snapshot = snapshot;
    render(<OverviewPage />);
    expect(screen.getByRole("heading", { name: "Robinhood Chain gas pricing", level: 1 })).toBeInTheDocument();
    expect(screen.getByText("Gas price now")).toBeInTheDocument();
    for (const [title, href] of [["Base fee", "/robinhood/base-fee"], ["Priority fees", "/robinhood/priority-fees"], ["Fast Feed", "/robinhood/fast-feed"], ["Fee flows", "/robinhood/fees"]]) {
      expect(screen.getAllByRole("link").find((l) => l.textContent?.startsWith(title))).toHaveAttribute("href", href);
    }
    expect(screen.getByRole("link", { name: "All owner actions" })).toHaveAttribute("href", "/robinhood/base-fee#owner");
  });

  it("drops the Fast Feed tile on a chain without one and says when tips are off", () => {
    shell.snapshot = { ...snapshot, fastFeed: null, activity: { ...activity, collectTips: false } };
    render(<OverviewPage />);
    expect(screen.getAllByRole("link").some((l) => l.textContent?.startsWith("Fast Feed"))).toBe(false);
    expect(screen.getByText("Off")).toBeInTheDocument();
  });
});
