import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { mockFastFeed, mockFastFeedSeries } from "@/lib/mock/activity";
import { BuyersCard, RoundCard, RoundsCard, SalesCard, SeatCard } from "./FastFeed";

const now = 1_797_534_000;
const feed = mockFastFeed(now + 600);
const history = mockFastFeedSeries("7d", now + 600).fastFeed!;
const nowMs = (now + 600) * 1000;
const quote = { ethUsd: { price: "3000", at: new Date(nowMs).toISOString(), source: "test" }, nowMs };

describe("Fast Feed", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(nowMs);
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it("says who can buy, what the next round will cost and how many seats are in use", () => {
    render(<RoundCard feed={{ ...feed, price: "10000000000000000", nextPrice: "11000000000000000", nextPriceMax: "80000000000000000" }} quote={quote} explorerUrl="https://x" />);
    expect(screen.getByText(/Holders only/)).toHaveTextContent("everyone else can buy in 20:00");
    expect(screen.getByText("+10.0%, up to 0.08")).toBeTruthy();
    expect(screen.getByText("$30.00")).toBeTruthy();
    expect(screen.getByText(`${feed.active!.buyers} holders`)).toBeTruthy();
    expect(screen.getByRole("img", { name: /target 25/ })).toBeTruthy();
  });

  it("gives no forecast while the owner has a change queued, and no dollars for another token", () => {
    render(<RoundCard feed={{ ...feed, token: "USDG", nextPrice: null, nextPriceMax: null, updateQueued: true, active: null, totals: null }} quote={quote} />);
    expect(screen.getByText("the owner has queued a change to the sale")).toBeTruthy();
    expect(screen.getByText("reading past sales")).toBeTruthy();
    expect(screen.queryByText(/^\$/)).toBeNull();
  });

  it("lists sales with what an order asked for when it was only partly filled", () => {
    const [sale] = history.recent;
    const { unmount } = render(<SalesCard live={[{ ...sale, tickets: 1, wanted: 3 }]} fetched={[]} known explorerUrl="https://x" />);
    expect(screen.getByText("1 of 3")).toBeTruthy();
    unmount();
    render(<SalesCard live={[]} fetched={[]} known={false} />);
    expect(screen.getByText("Reading past sales.")).toBeTruthy();
    cleanup();
    render(<SalesCard live={[]} fetched={[]} known />);
    expect(screen.getByText("No sale recorded yet.")).toBeTruthy();
  });

  it("charts the rounds, and says when none sold", () => {
    const { unmount } = render(<RoundsCard history={history} target={25} phrase="last 7 days" quote={quote} />);
    expect(screen.getByRole("figure", { name: /by round, last 7 days/ })).toBeTruthy();
    expect(screen.getByText("target now")).toBeTruthy();
    unmount();
    render(<RoundsCard history={{ ...history, total: { ...history.total, tickets: 0 } }} target={null} phrase="last hour" quote={quote} />);
    expect(screen.getByText("No tickets were sold in these rounds.")).toBeTruthy();
  });

  it("reports buyers, and marks what the rescan has not reached as unknown", () => {
    const { unmount } = render(<BuyersCard history={{ ...history, total: { ...history.total, tickets: 10, wanted: 13 } }} quote={quote} everything={false} />);
    expect(screen.getByText("Unfilled demand").closest("div")!.parentElement).toHaveTextContent("3");
    expect(screen.getByText(/bought for the first time/)).toBeTruthy();
    expect(screen.getAllByRole("row")).toHaveLength(11);
    unmount();
    render(<BuyersCard history={{ ...history, total: { ...history.total, wanted: null, keys: null }, topBuyers: [] }} quote={quote} everything />);
    expect(screen.getAllByText("rereading past sales")).toHaveLength(2);
    expect(screen.queryByText(/bought for the first time/)).toBeNull();
  });

  it("prices a seat only over windows whose rounds had sales", () => {
    const { unmount } = render(<SeatCard history={{ ...history, seatCosts: [{ seconds: 86_400, rounds: 1, priced: 1, cost: "1000000000000000000" }, { seconds: 604_800, rounds: 10, priced: 9, cost: "5" }, { seconds: 2_592_000, rounds: 10, priced: 2, cost: "5" }] }} quote={quote} />);
    expect(screen.getByText("Last 24 hours")).toBeTruthy();
    expect(screen.getByText(/9 of 10 rounds had a sale/)).toBeTruthy();
    expect(screen.queryByText("Last 30 days")).toBeNull();
    unmount();
    render(<SeatCard history={{ ...history, seatCosts: [] }} quote={quote} />);
    expect(screen.getByText(/Too few recent rounds/)).toBeTruthy();
  });
});
