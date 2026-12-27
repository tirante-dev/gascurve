import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { MOCK_NETWORKS } from "@/lib/mock/defs";
import { MockWorld } from "@/lib/mock/world";
import type { LiveSnapshot } from "@/types";
import { PriorityFees, TopContracts } from "./PriorityFees";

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

  it("keeps the contracts table inside a phone and every figure on it: dollars move under the ETH below sm", () => {
    const { container } = render(<TopContracts contracts={activity.topContracts} total={activity.hour!} explorerUrl="https://x" price={2000} />);
    expect(container.firstElementChild).toHaveClass("overflow-x-auto");
    const { address, txs } = activity.topContracts[0];
    const link = screen.getByRole("link", { name: `${address!.slice(0, 6)}…${address!.slice(-4)}` });
    expect(link).toHaveAttribute("title", address);
    expect(screen.getByText("Tips, USD")).toHaveClass("hidden", "sm:table-cell");
    const cells = container.querySelectorAll("tbody tr")[0].children;
    expect(cells[1]).toHaveTextContent(`of ${txs.toLocaleString("en-US")}`);
    expect(cells[2].querySelector("span")).toHaveClass("block", "sm:hidden");
    expect(cells[3]).toHaveClass("hidden", "sm:table-cell");
    expect(cells[2].querySelector("span")!.textContent).toBe(cells[3].textContent);
  });
});
