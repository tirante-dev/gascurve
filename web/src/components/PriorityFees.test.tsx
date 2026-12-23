import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { MOCK_NETWORKS } from "@/lib/mock/defs";
import { MockWorld } from "@/lib/mock/world";
import type { LiveSnapshot } from "@/types";
import { FastFeedCard, PriorityFees } from "./PriorityFees";

const now = 1_797_534_000;
const live = new MockWorld(MOCK_NETWORKS[0], now).snapshot(now);
const activity = live.activity!;

const show = (snapshot: LiveSnapshot | null) => render(<PriorityFees snapshot={snapshot} blocks={[]} />);

describe("PriorityFees", () => {
  it("shows the last minute's bids, and leaves the hour to the history at the page's range", () => {
    show(live);
    expect(screen.getByText("What to bid, last 60 s")).toBeTruthy();
    expect(screen.queryByText("Transactions, last hour")).toBeNull();
    // The ticket round has a page of its own now.
    expect(screen.queryByText("Revenue, last 24 h")).toBeNull();
  });

  it("shows the ticket round on its own card, with revenue over the page's range when it has one", () => {
    const { unmount } = render(<FastFeedCard feed={live.fastFeed!} explorerUrl="https://x" inRange={{ phrase: "last 7 days", revenue: "2100000000000000", tickets: 3 }} />);
    expect(screen.getByText("Revenue, last 7 days")).toBeTruthy();
    expect(screen.getByText("3 tickets")).toBeTruthy();
    expect(screen.queryByText("Revenue, last 24 h")).toBeNull();
    expect(screen.getByText("Revenue, all time")).toBeTruthy();
    unmount();
    render(<FastFeedCard feed={live.fastFeed!} explorerUrl="https://x" />);
    expect(screen.getByText("Revenue, last 24 h")).toBeTruthy();
    expect(screen.getByRole("link", { name: "Ticket contract" })).toBeTruthy();
  });

  it("prices WETH tickets and revenue in dollars beside the token, and leaves any other token alone", () => {
    const feed = { ...live.fastFeed!, token: "WETH", decimals: 18, price: "10000000000000000", totals: { tickets: 4, buyers: 2, revenue: "1000000000000000000", dayRevenue: "20000000000000000" } };
    const ethUsd = { price: "3000", at: live.sampledAt, source: "test" };
    const nowMs = Date.parse(live.sampledAt);
    const { unmount } = render(<FastFeedCard feed={feed} quote={{ ethUsd, nowMs }} inRange={{ phrase: "last hour", revenue: "50000000000000000", tickets: 5 }} />);
    // 0.01 WETH a ticket, 0.05 in range, 1 all time, at $3,000.
    expect(screen.getByText("$30.00")).toBeTruthy();
    expect(screen.getByText("$150.0")).toBeTruthy();
    expect(screen.getByText("$3,000.0")).toBeTruthy();
    expect(screen.getByText("5 tickets")).toBeTruthy();
    unmount();
    render(<FastFeedCard feed={{ ...feed, token: "USDC", decimals: 6 }} quote={{ ethUsd, nowMs }} />);
    expect(screen.queryByText(/^\$/)).toBeNull();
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
  });

  it("bounds a sub-cent dollar figure instead of rounding it up to a cent", () => {
    const priced = { ...live, ethUsd: { price: "3000", at: live.sampledAt, source: "test" } };
    // 1e-6 ETH at $3,000 is $0.003: less than a cent, never "$0.01".
    const { rerender } = show({ ...priced, activity: { ...activity, minute: { ...activity.minute!, tipsWei: "1000000000000" } } });
    expect(screen.getByText("<$0.01")).toBeTruthy();
    expect(screen.queryByText("$0.01")).toBeNull();
    rerender(<PriorityFees snapshot={{ ...priced, activity: { ...activity, minute: { ...activity.minute!, tipsWei: "0" } } }} blocks={[]} />);
    expect(screen.getAllByText("$0.00").length).toBeGreaterThan(0);
  });

  it("tells an unknown minute from a minute without tips", () => {
    const { rerender } = show({ ...live, activity: { ...activity, minute: null } });
    expect(screen.getByText("Collecting the first minute.")).toBeTruthy();
    rerender(<PriorityFees snapshot={{ ...live, activity: { ...activity, minute: { ...activity.minute!, tipPrice: null } } }} blocks={[]} />);
    expect(screen.getByText(/Nobody tipped/)).toBeTruthy();
  });
});
