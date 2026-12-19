import { fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { MOCK_NETWORKS } from "@/lib/mock/defs";
import { MockWorld } from "@/lib/mock/world";
import type { ActivityRange, ActivitySeries } from "@/types";
import { formatStep, gweiTick, PgaHistory } from "./PgaHistory";

const now = 1_797_534_000;
const world = new MockWorld(MOCK_NETWORKS[1], now);

const state = vi.fn();
vi.mock("@/hooks/useActivity", () => ({ useActivity: (network: string | null, range: ActivityRange) => state(network, range) }));

const loaded = (data: ActivitySeries | null, error: string | null = null) => ({ data, error, loading: false, updatedAt: null, refresh: () => {} });
const show = (collectTips: boolean | null = true) => render(<PgaHistory network="arbitrum-one" collectTips={collectTips} ethUsd={null} nowMs={now * 1000} explorerUrl="https://x" />);

describe("PgaHistory", () => {
  afterEach(() => state.mockReset());

  it("shows totals, coverage, charts, contracts and Fast Feed sales", () => {
    const series = world.activitySeries("90d", now);
    state.mockReturnValue(loaded(series));
    const { container } = show();
    expect(screen.getByText("Priority fees, history")).toBeTruthy();
    expect(screen.getByText("Tips paid")).toBeTruthy();
    expect(screen.getByText(/Totals cover/)).toBeTruthy();
    expect(screen.getByText("Tips paid, ETH per day")).toBeTruthy();
    expect(container.querySelector(`a[href="https://x/address/${series.topContracts[0].address}"]`)).toBeTruthy();
    expect(screen.getByText("Fast Feed tickets, last 90d")).toBeTruthy();
  });

  it("asks for another range from its tabs, keeping the last one up while it loads or fails", () => {
    state.mockReturnValue(loaded(world.activitySeries("24h", now)));
    show();
    expect(state).toHaveBeenLastCalledWith("arbitrum-one", "24h");
    state.mockReturnValue({ ...loaded(null), loading: true });
    fireEvent.click(screen.getByRole("button", { name: "7d" }));
    expect(state).toHaveBeenLastCalledWith("arbitrum-one", "7d");
    expect(screen.getByText("Priority fees, history")).toBeTruthy();
    state.mockReturnValue(loaded(null, "timed out"));
    fireEvent.click(screen.getByRole("button", { name: "90d" }));
    expect(screen.getByText(/Could not load tip history: timed out/)).toBeTruthy();
    expect(screen.getByRole("button", { name: "24h" })).toBeTruthy();
  });

  it("draws nothing for a network that has never answered", () => {
    state.mockReturnValue(loaded(null, "not found"));
    expect(show().container.innerHTML).toBe("");
  });

  it("says when there is no tip price to draw rather than drawing an empty log axis", () => {
    const series = world.activitySeries("24h", now);
    state.mockReturnValue(loaded({ ...series, points: series.points.map((p) => ({ ...p, activity: p.activity && { ...p.activity, tipPrice: null } })) }));
    show();
    expect(screen.getByText(/No tip prices to show/)).toBeTruthy();
  });

  it("leaves out the tip charts where the chain does not collect tips", () => {
    state.mockReturnValue(loaded({ ...world.activitySeries("24h", now), fastFeed: null }));
    show(false);
    expect(screen.queryByText("Tips paid")).toBeNull();
    expect(screen.getByText("Transactions")).toBeTruthy();
    expect(screen.queryByText(/Fast Feed tickets/)).toBeNull();
  });

  it("says when a range is empty, when nobody tipped and when no ticket sold", () => {
    const series = world.activitySeries("24h", now);
    state.mockReturnValue(loaded({ ...series, points: [], fastFeed: { token: "USDG", decimals: 6, points: [] } }, "boom"));
    show();
    expect(screen.getByText("No activity recorded in this range yet.")).toBeTruthy();
    expect(screen.getByText("No tickets were sold in this range.")).toBeTruthy();
    expect(screen.getByText(/Could not load tip history: boom/)).toBeTruthy();
    state.mockReturnValue(loaded({ ...series, topContracts: [] }));
    show();
    expect(screen.getByText("Nobody tipped in this range.")).toBeTruthy();
  });

  it("draws nothing before the first answer", () => {
    state.mockReturnValue(loaded(null));
    expect(show().container.innerHTML).toBe("");
  });
});

describe("gweiTick", () => {
  it("formats a positive gwei value and blanks anything a log axis should not show", () => {
    expect(gweiTick(2)).toMatch(/gwei/);
    expect(gweiTick(2e12)).not.toBe("");
    for (const v of [0, -1, Number.NaN, Number.POSITIVE_INFINITY]) expect(gweiTick(v)).toBe("");
  });
});

describe("formatStep", () => {
  it("names a step as a reader would", () => {
    expect(formatStep(60)).toBe("minute");
    expect(formatStep(900)).toBe("15 min");
    expect(formatStep(3600)).toBe("hour");
    expect(formatStep(21_600)).toBe("6 h");
    expect(formatStep(86_400)).toBe("day");
    expect(formatStep(172_800)).toBe("2 days");
  });
});
