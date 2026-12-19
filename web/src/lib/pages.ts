// The network's pages, in tab order, and the rules that keep them one site: where each old section
// anchor now lives, which history range a page draws when the shared control is on Live, and how a
// network switch keeps the reader on the page they were reading. Pure, so it is testable without a DOM.

import { isHeroRange, type HeroRange } from "@/lib/hero";
import type { SeriesRange } from "@/types";

export type PageId = "overview" | "base-fee" | "priority-fees" | "fast-feed" | "fees";

export type PageDef = { id: PageId; title: string; tab: string; path: string };

export const PAGES: readonly PageDef[] = [
  { id: "overview", title: "Overview", tab: "Overview", path: "" },
  { id: "base-fee", title: "Base fee", tab: "Base fee", path: "base-fee" },
  { id: "priority-fees", title: "Priority fees", tab: "Priority fees", path: "priority-fees" },
  { id: "fast-feed", title: "Fast Feed", tab: "Fast Feed", path: "fast-feed" },
  { id: "fees", title: "Fee flows", tab: "Fee flows", path: "fees" },
];

export function getPage(id: PageId): PageDef {
  return PAGES.find((p) => p.id === id)!;
}

export function pageHref(network: string, id: PageId, hash?: string, search = ""): string {
  const { path } = getPage(id);
  const base = `/${encodeURIComponent(network)}${path ? `/${path}` : ""}${search}`;
  return hash ? `${base}#${hash}` : base;
}

/** The page a pathname is on: `/robinhood/base-fee` is the base fee, anything unknown the overview. */
export function pageFromPath(pathname: string): PageId {
  const segment = pathname.split("/").filter(Boolean)[1] ?? "";
  return PAGES.find((p) => p.path === segment)?.id ?? "overview";
}

/**
 * Every section id the single page used to have, and the page it moved to. Old links and bookmarks
 * (`/robinhood#history`) land on the overview, which forwards them; `data-method` is on every page.
 */
export const SECTION_PAGE: Readonly<Record<string, PageId>> = {
  live: "base-fee",
  pricer: "base-fee",
  explainer: "base-fee",
  history: "base-fee",
  owner: "base-fee",
  tips: "priority-fees",
  "tips-history": "priority-fees",
  "fast-feed": "fast-feed",
  fees: "fees",
  l1: "fees",
};

/**
 * Where an old anchor on the overview should go now, query kept, or null when it belongs on the
 * overview. Own keys only: `#constructor` is no section, whatever the object's prototype says.
 */
export function legacyAnchorHref(network: string, hash: string, search = ""): string | null {
  const id = hash.replace(/^#/, "");
  return Object.hasOwn(SECTION_PAGE, id) ? pageHref(network, SECTION_PAGE[id], id, search) : null;
}

/** The same page on another network: `/4663/fees` becomes `/robinhood/fees`. */
export function swapNetwork(pathname: string, network: string): string {
  const rest = pathname.split("/").filter(Boolean).slice(1);
  return `/${[encodeURIComponent(network), ...rest].join("/")}`;
}

/**
 * The range a bucketed view draws for the shared control. Live is the block ring, which only the live
 * charts have; a history chart shows the hour that ring sits at the end of.
 */
export function historyRange(range: HeroRange): SeriesRange {
  return range === "live" ? "1h" : range;
}

export const RANGE_PARAM = "range";

/** The range a URL's query names, or null for none or one that is not a range. */
export function rangeFromSearch(search: string): HeroRange | null {
  const raw = new URLSearchParams(search).get(RANGE_PARAM);
  return raw !== null && isHeroRange(raw) ? raw : null;
}

/**
 * The query with the range in it, Live spelled out too: a bare address means "my last choice", so a
 * copied Live link would otherwise open on whatever range its reader last picked.
 */
export function searchWithRange(search: string, range: HeroRange): string {
  const params = new URLSearchParams(search);
  params.set(RANGE_PARAM, range);
  return `?${params.toString()}`;
}
