// Site level metadata: the canonical origin, the copy the crawlers and social cards read, and the
// network list the sitemap and index page fall back to. Pure, so it is testable without a DOM or api.

import type { Metadata } from "next";
import { pageHref, type PageId } from "@/lib/pages";
import { networkLabel } from "@/utils/network";

export const SITE_NAME = "gascurve";

/** The origin every canonical URL, the sitemap and the social card images resolve against. The published
 * image bakes this at build time; the fallback matches, so forgetting the variable still emits absolute
 * URLs rather than localhost ones. */
export const DEFAULT_SITE_URL = "https://gascurve.com";

/**
 * `value` as a bare origin, or null when it is not an absolute http(s) URL. Any path is dropped: Next
 * joins metadataBase's pathname onto every relative metadata URL, so an origin carrying a path would
 * emit canonicals under it while the app, which sets no basePath, still serves them at the root.
 */
export function normalizeSiteUrl(value: string | undefined): string | null {
  if (value === undefined || value.trim() === "") return null;
  let url: URL;
  try {
    url = new URL(value.trim());
  } catch {
    return null;
  }
  if (url.protocol !== "http:" && url.protocol !== "https:") return null;
  return url.origin;
}

export const SITE_URL = normalizeSiteUrl(process.env.NEXT_PUBLIC_SITE_URL) ?? DEFAULT_SITE_URL;

export function absoluteUrl(path: string, base: string = SITE_URL): string {
  return `${base}${path.startsWith("/") ? path : `/${path}`}`;
}

/** The chain the site is about; everything else is there for comparison, which orders the index page. */
export const PRIMARY_NETWORK = "robinhood";
export const PRIMARY_NETWORK_NAME = "Robinhood Chain";

export type SiteNetwork = { name: string; displayName: string; chainId: number; primary: boolean };

/** The networks the published site serves, mirroring config.yaml. The api is the authority at runtime, but
 * the sitemap and server rendered titles are built where it cannot be fetched, so add a network here too,
 * and drop one here when config.yaml turns it off: the api hides a disabled network from every route,
 * which the index page and the sitemap, rendered without it, cannot know. */
export const SITE_NETWORKS: readonly SiteNetwork[] = [
  { name: PRIMARY_NETWORK, displayName: PRIMARY_NETWORK_NAME, chainId: 4663, primary: true },
  { name: "robinhood-testnet", displayName: "Robinhood Chain Testnet", chainId: 46630, primary: false },
  { name: "arbitrum-one", displayName: "Arbitrum One", chainId: 42161, primary: false },
  { name: "arbitrum-sepolia", displayName: "Arbitrum Sepolia", chainId: 421614, primary: false },
];

/** A route's network as the site knows it, by name or chain id, for what renders before the api answers. */
export function siteNetwork(param: string): SiteNetwork | undefined {
  return SITE_NETWORKS.find((n) => n.name === param || String(n.chainId) === param);
}

/** What to call a network in server rendered copy: config.yaml's name, or the route parameter title cased. */
export function networkDisplayName(param: string): string {
  return SITE_NETWORKS.find((n) => n.name === param)?.displayName ?? networkLabel(param);
}

export const SITE_TAGLINE = "Live gas prices for Arbitrum Nitro chains";

export const SITE_DESCRIPTION = `Live and historical gas prices for ${PRIMARY_NETWORK_NAME}: Nitro base fees, constraint backlogs, owner changes, fee destinations and ArbOS-attributed batch costs.`;

export const SITE_TITLE = `${PRIMARY_NETWORK_NAME} gas tracker · ${SITE_NAME}`;

/** The card the pages outside a network share, named here rather than dropped in as an opengraph-image
 * file: a page that sets its own openGraph replaces the whole object, images included. */
export const CARD_IMAGE = {
  url: "/og-card.png",
  width: 1200,
  height: 630,
  alt: `The ${SITE_NAME} wordmark over a rising base fee curve, above the line "Live and historical gas prices for ${PRIMARY_NETWORK_NAME}".`,
} as const;

export const CARD_SIZE = { width: 1200, height: 630 } as const;

/** Where a network's card is drawn: app/[network]/card/route.tsx reads the live snapshot as the card is
 * asked for, so a posted link previews the fee the chain was charging at that moment. */
export function cardPath(network: string): string {
  return `/${encodeURIComponent(network)}/card`;
}

/** A network's card, as a page's metadata names it. The alt text is written once and the card is not, so
 * it says what the picture would have shown a reader who cannot see it, never what the reading was. */
export function cardImage(network: string) {
  const name = networkDisplayName(network);
  return {
    url: cardPath(network),
    ...CARD_SIZE,
    alt: `A gauge of the ${name} base fee against its floor as it stood when the card was drawn, with the fee in gwei and the block it came from, or an unlit gauge when no reading could be taken.`,
  };
}

/** The metadata a network scoped page carries. Every route under /[network] builds it here, so they agree. */
export function pageMetadata({ network, title, description, path, canonical }: { network: string; title: string; description: string; path: string; canonical: boolean }): Metadata {
  const images = [cardImage(network)];
  return {
    title,
    description,
    ...(canonical ? { alternates: { canonical: path } } : { robots: { index: false, follow: true } }),
    openGraph: { type: "website", siteName: SITE_NAME, url: absoluteUrl(path), title, description, images },
    twitter: { card: "summary_large_image", title, description, images },
  };
}

const PAGE_SEO: Record<PageId, { title: (name: string) => string; description: (name: string) => string }> = {
  overview: {
    title: (name) => `${name} gas tracker: live base fee and tips`,
    description: (name) => `Live gas prices for ${name}: the base fee and the going tip in one figure, with pages for the pricer, priority fees, Fast Feed and fee flows.`,
  },
  "base-fee": {
    title: (name) => `${name} base fee: pricer, backlogs and history`,
    description: (name) => `The ${name} Nitro base fee pricer live: its constraint backlogs, the equation, history at every range and owner parameter changes.`,
  },
  "priority-fees": {
    title: (name) => `${name} priority fees: live tips and history`,
    description: (name) => `What ${name} transactions tip above the base fee: the live bid ladder, who tips, and tip history over every range.`,
  },
  "fast-feed": {
    title: (name) => `${name} Fast Feed tickets`,
    description: (name) => `The ${name} Fast Feed ticket round live, its price and sales, and ticket history over every range.`,
  },
  fees: {
    title: (name) => `${name} fee flows and L1 costs`,
    description: (name) => `Where ${name} fees go, by destination, and ArbOS-attributed batch-posting cost against poster fees.`,
  },
};

/** The metadata of one of a network's pages. A chain-id route renders the same page; only the name form is canonical. */
export function networkPageMetadata(network: string, id: PageId, canonical: boolean): Metadata {
  const name = networkDisplayName(network);
  const seo = PAGE_SEO[id];
  return pageMetadata({ network, title: seo.title(name), description: seo.description(name), path: pageHref(network, id), canonical });
}
