import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { MOCK_NETWORKS } from "@/lib/mock/defs";
import { MockWorld } from "@/lib/mock/world";
import type { LiveSnapshot } from "@/types";
import { PriorityFees } from "./PriorityFees";

const now = 1_797_534_000;
const live = new MockWorld(MOCK_NETWORKS[0], now).snapshot(now);
const activity = live.activity!;

const show = (snapshot: LiveSnapshot | null) => render(<PriorityFees snapshot={snapshot} blocks={[]} explorerUrl="https://x" />);

describe("PriorityFees", () => {
  it("shows bids, the hour, its contracts and the ticket round", () => {
    const { container } = show(live);
    expect(screen.getByText("What to bid, last 60 s")).toBeTruthy();
    expect(screen.getByText("Transactions, last hour")).toBeTruthy();
    expect(container.querySelector(`a[href="https://x/address/${activity.topContracts[0].address}"]`)).toBeTruthy();
    expect(screen.getByText("contract creations")).toBeTruthy();
    expect(screen.getByText("Revenue, last 24 h")).toBeTruthy();
  });

  it("draws nothing for an api without activity", () => {
    expect(show({ ...live, activity: undefined }).container.innerHTML).toBe("");
    expect(show(null).container.innerHTML).toBe("");
  });

  it("drops the bids where the chain does not collect tips", () => {
    show({ ...live, activity: { ...activity, collectTips: false }, fastFeed: null });
    expect(screen.getByText(/does not collect tips now/)).toBeTruthy();
    expect(screen.queryByText("What to bid, last 60 s")).toBeNull();
    expect(screen.queryByText("Tips wasted")).toBeNull();
    expect(screen.getByText("Transactions, last hour")).toBeTruthy();
  });

  it("bounds a sub-cent dollar figure instead of rounding it up to a cent", () => {
    const priced = { ...live, ethUsd: { price: "3000", at: live.sampledAt, source: "test" } };
    const hour = { ...activity.hour!, tipsWei: "0", medianFeeWei: "1000000000000" };
    const minute = activity.minute ? { ...activity.minute, tipsWei: "0" } : null;
    // 1e-6 ETH at $3,000 is $0.003: less than a cent, never "$0.01".
    show({ ...priced, activity: { ...activity, hour, minute } });
    expect(screen.getByText("<$0.01")).toBeTruthy();
    expect(screen.queryByText("$0.01")).toBeNull();
    expect(screen.getAllByText("$0.00").length).toBeGreaterThan(0);
  });

  it("tells an unknown minute from a minute without tips", () => {
    const { rerender } = show({ ...live, activity: { ...activity, minute: null } });
    expect(screen.getByText("Collecting the first minute.")).toBeTruthy();
    rerender(<PriorityFees snapshot={{ ...live, activity: { ...activity, minute: { ...activity.minute!, tipPrice: null } } }} blocks={[]} />);
    expect(screen.getByText(/Nobody tipped/)).toBeTruthy();
  });
});
