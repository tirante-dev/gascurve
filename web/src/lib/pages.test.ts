import { describe, expect, it } from "vitest";
import { CHART_SECTIONS } from "./chartViews";
import { getPage, historyRange, legacyAnchorHref, pageFromPath, pageHref, PAGES, rangeFromSearch, searchWithRange, SECTION_PAGE, swapNetwork } from "./pages";

describe("the network's pages", () => {
  it("lists the overview first, then each drill-down, with unique paths", () => {
    expect(PAGES.map((p) => p.id)).toEqual(["overview", "base-fee", "priority-fees", "fast-feed", "fees"]);
    expect(new Set(PAGES.map((p) => p.path)).size).toBe(PAGES.length);
    expect(getPage("fast-feed").title).toBe("Fast Feed");
  });

  it("builds hrefs, encoding the network and keeping an anchor", () => {
    expect(pageHref("robinhood", "overview")).toBe("/robinhood");
    expect(pageHref("robinhood", "fees", "l1")).toBe("/robinhood/fees#l1");
    expect(pageHref("robin hood", "base-fee")).toBe("/robin%20hood/base-fee");
  });

  it("reads which page a path is on, falling back to the overview", () => {
    expect(pageFromPath("/robinhood")).toBe("overview");
    expect(pageFromPath("/robinhood/priority-fees")).toBe("priority-fees");
    expect(pageFromPath("/robinhood/nope")).toBe("overview");
    expect(pageFromPath("/")).toBe("overview");
  });

  it("forwards every old section anchor to the page that has it, and leaves the rest", () => {
    for (const section of CHART_SECTIONS) expect(SECTION_PAGE[section]).toBeDefined();
    expect(legacyAnchorHref("robinhood", "#history")).toBe("/robinhood/base-fee#history");
    expect(legacyAnchorHref("robinhood", "tips")).toBe("/robinhood/priority-fees#tips");
    expect(legacyAnchorHref("robinhood", "#data-method")).toBeNull();
    expect(legacyAnchorHref("robinhood", "")).toBeNull();
    for (const key of ["constructor", "toString", "__proto__", "hasOwnProperty"]) expect(legacyAnchorHref("robinhood", `#${key}`)).toBeNull();
    expect(legacyAnchorHref("robinhood", "#history", "?utm_source=x&range=7d")).toBe("/robinhood/base-fee?utm_source=x&range=7d#history");
  });

  it("swaps the network and keeps the page", () => {
    expect(swapNetwork("/4663/fees", "robinhood")).toBe("/robinhood/fees");
    expect(swapNetwork("/robinhood", "arbitrum-one")).toBe("/arbitrum-one");
    expect(swapNetwork("/", "robinhood")).toBe("/robinhood");
  });
});

describe("the shared range", () => {
  it("reads Live as the last hour wherever only buckets can be drawn", () => {
    expect(historyRange("live")).toBe("1h");
    expect(historyRange("90d")).toBe("90d");
  });

  it("reads a range from the query and ignores anything else", () => {
    expect(rangeFromSearch("?range=7d")).toBe("7d");
    expect(rangeFromSearch("?range=live")).toBe("live");
    expect(rangeFromSearch("?range=2h")).toBeNull();
    expect(rangeFromSearch("")).toBeNull();
  });

  it("writes a range into the query, leaving Live and every other parameter alone", () => {
    expect(searchWithRange("", "30d")).toBe("?range=30d");
    expect(searchWithRange("?range=30d", "live")).toBe("?range=live");
    expect(searchWithRange("?x=1&range=1h", "all")).toBe("?x=1&range=all");
    expect(searchWithRange("?x=1&range=1h", "live")).toBe("?x=1&range=live");
  });
});
