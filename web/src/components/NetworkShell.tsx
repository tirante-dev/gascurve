"use client";

import Link from "next/link";
import { usePathname, useRouter } from "next/navigation";
import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useSyncExternalStore, type ReactNode } from "react";
import { useApi, type ApiState } from "@/hooks/useApi";
import type { LiveState } from "@/hooks/useLive";
import { useNetwork } from "@/hooks/useNetwork";
import { useNetworkLive } from "@/hooks/useNetworkLive";
import type { SmoothedLive } from "@/hooks/useSmoothedLive";
import { useRefreshOnOwnerAction, useSeries } from "@/hooks/useSeries";
import { getOwnerActions } from "@/lib/api/constraints";
import { getStatus, listNetworks } from "@/lib/api/networks";
import { heroRange, heroRangeOnServer, resetHeroRange, setHeroRange, subscribeHeroRange, type HeroRange } from "@/lib/hero";
import { latestConstraintAction } from "@/lib/ownerActions";
import { historyRange, legacyAnchorHref, pageFromPath, pageHref, PAGES, rangeFromSearch, searchWithRange, type PageId } from "@/lib/pages";
import { siteNetwork } from "@/lib/seo";
import { parseTimeWindow } from "@/lib/timeWindow";
import type { LiveSnapshot, LiveStatus, Network, OwnerAction, PricerModel, Series, SeriesRange } from "@/types";
import { canonicalNetworkName, findNetwork, isUnknownNetwork, matchingNetworkStatus, networkPricerModel } from "@/utils/network";
import { DataFooter } from "./DataFooter";
import { HERO_RANGE_OPTIONS } from "./LiveHero";
import { NetworkSwitcher } from "./NetworkSwitcher";
import { HowItWorksLink, PageHeader } from "./PageHeader";
import { Reserve, StatusPill } from "./primitives";
import { RangeTabs } from "./RangeTabs";
import { ThemeToggle } from "./ThemeToggle";
import { SelectedWindow } from "./TimeZoom";

/** How often the REST owner-action list is revalidated; the socket carries new ones in between. */
export const OWNER_ACTION_REFETCH_MS = 300_000;

export function mergeActions(fetched: OwnerAction[] | null, live: OwnerAction[]): OwnerAction[] | null {
  if (!fetched) return live.length > 0 ? live : null;
  const seen = new Set(fetched.map((a) => `${a.txHash}-${a.block}`));
  const fresh = live.filter((a) => !seen.has(`${a.txHash}-${a.block}`));
  return [...fresh, ...fetched].sort((a, b) => b.block - a.block);
}

/** Everything the network's pages share. One provider holds it, so moving between tabs keeps the socket,
 * the block ring and the range. */
export type NetworkShellValue = {
  name: string;
  info: Network | null;
  displayName: string;
  model: PricerModel;
  live: LiveState;
  smooth: SmoothedLive;
  snapshot: LiveSnapshot | null;
  status: LiveStatus;
  /** The persisted owner actions with the socket's new ones in front; null until either has answered. */
  actions: OwnerAction[] | null;
  actionsState: Pick<ApiState<OwnerAction[]>, "loading" | "error">;
  /** A pricing call that arrived over the socket this session, which the pages must announce. */
  changed: OwnerAction | null;
  range: HeroRange;
  setRange: (range: HeroRange) => void;
  /** The range a bucketed chart draws: the shared one, with Live read as its last hour. */
  history: SeriesRange;
  series: ApiState<Series>;
};

const ShellContext = createContext<NetworkShellValue | null>(null);

export function useNetworkShell(): NetworkShellValue {
  const value = useContext(ShellContext);
  if (value === null) throw new Error("useNetworkShell outside NetworkShell");
  return value;
}

/** Whether a tab belongs in the bar. Fast Feed only on a chain that has one; until the first snapshot
 * says, the tab stays, so it does not blink in. An api too old to say (undefined) has no Fast Feed to show. */
export function tabVisible(id: PageId, snapshot: LiveSnapshot | null, current: PageId): boolean {
  if (id !== "fast-feed" || current === id) return true;
  return snapshot === null || snapshot.fastFeed != null;
}

function writeRangeToUrl(): void {
  // Read from the store, not a render: an effect in the same commit may just have moved it.
  const next = searchWithRange(window.location.search, heroRange());
  if (next === window.location.search) return;
  window.history.replaceState(window.history.state, "", `${window.location.pathname}${next}${window.location.hash}`);
}

/**
 * Keeps the shared range and the address bar in step. On arrival and on every move through history
 * (the shell stays mounted across tabs, Back included) a `?range=` in the address wins over the
 * stored choice; a choice made here is written back, so a copied link opens the same view.
 */
function useRangeInUrl(range: HeroRange, pathname: string): void {
  useEffect(() => {
    const fromUrl = rangeFromSearch(window.location.search);
    if (fromUrl !== null && fromUrl !== heroRange()) setHeroRange(fromUrl);
    else writeRangeToUrl();
  }, [pathname]);
  useEffect(writeRangeToUrl, [range]);
}

function PageTabs({ name, current, snapshot, range }: { name: string; current: PageId; snapshot: LiveSnapshot | null; range: HeroRange }) {
  return (
    // The vertical padding keeps a keyboard focus ring inside the scroller, which would clip it.
    <nav aria-label="Pages" className="-mx-4 overflow-x-auto px-4 pt-1 sm:mx-0 sm:px-0">
      <ul className="flex min-w-max gap-1 border-b border-hairline">
        {PAGES.filter((p) => tabVisible(p.id, snapshot, current)).map((p) => {
          const on = p.id === current;
          return (
            <li key={p.id}>
              <Link
                href={pageHref(name, p.id, undefined, searchWithRange("", range))}
                aria-current={on ? "page" : undefined}
                className={`-mb-px inline-block border-b-2 px-3 py-2 text-sm whitespace-nowrap ${on ? "border-accent font-medium text-ink" : "border-transparent text-ink-2 hover:text-ink"}`}
              >
                {p.tab}
              </Link>
            </li>
          );
        })}
      </ul>
    </nav>
  );
}

const LIVE_CAPTION = "Live: last 2 min, history: last 1h · times local";

/** The one range control and the one statement of what the times mean, on every page. */
function RangeBar({ range, onChange, status, loading }: { range: HeroRange; onChange: (range: HeroRange) => void; status: LiveStatus; loading: boolean }) {
  const window = parseTimeWindow(range);
  return (
    <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 py-2">
      <RangeTabs options={HERO_RANGE_OPTIONS} value={range} onChange={onChange} label="Time range for every chart" loading={loading} />
      <div className="flex flex-wrap items-center gap-2">
        {/* The server renders Live and the browser may restore another range: the reserve keeps that swap in place. */}
        {window !== null ? <SelectedWindow window={window} onReset={resetHeroRange} announce /> : null}
        <span className={`text-xs text-ink-3 ${window === null ? "" : "hidden"}`}>
          <Reserve widest={LIVE_CAPTION} className="lg:text-right">{range === "live" ? LIVE_CAPTION : "Times local"}</Reserve>
        </span>
        {/* First on its own row below lg, so the caption's reserved width trails off the end rather than
            opening a gap before the pill. */}
        <span className="flex max-lg:order-first">
          <StatusPill status={status} announce={false} />
        </span>
      </div>
    </div>
  );
}

export function NetworkShell({ network: routeNetwork, children }: { network: string; children: ReactNode }) {
  const { network, setNetwork, replaceNetwork } = useNetwork();
  const router = useRouter();
  const pathname = usePathname() ?? `/${routeNetwork}`;
  const current = pageFromPath(pathname);
  const name = network || routeNetwork;
  const range = useSyncExternalStore(subscribeHeroRange, heroRange, heroRangeOnServer);
  useRangeInUrl(range, pathname);
  const history = historyRange(range);

  const { live, smooth, snapshot } = useNetworkLive(name);
  const series = useSeries(name, history);
  const networks = useApi("networks", useCallback((signal: AbortSignal) => listNetworks({ signal }), []), { refetchMs: 300_000 });
  const apiStatus = useApi("status", useCallback((signal: AbortSignal) => getStatus({ signal }), []), { refetchMs: 60_000 });
  // Owner actions are pushed over the socket as they happen; the REST list is the record that survives a
  // reconnect. It is revalidated on an interval and again on every reorg, so a persisted action on an
  // orphaned block is replaced rather than left on screen.
  const ownerActions = useApi(`${name}:owner-actions`, useCallback((signal: AbortSignal) => getOwnerActions(name, { signal }), [name]), { refetchMs: OWNER_ACTION_REFETCH_MS });
  const refreshOwnerActions = ownerActions.refresh;
  const seenReorgs = useRef(live.reorgs);
  useEffect(() => {
    if (live.reorgs === seenReorgs.current) return;
    seenReorgs.current = live.reorgs;
    refreshOwnerActions();
  }, [live.reorgs, refreshOwnerActions]);
  useRefreshOnOwnerAction(live.ownerActions, series.refresh);
  const actions = useMemo(() => mergeActions(ownerActions.data, live.ownerActions), [ownerActions.data, live.ownerActions]);
  // Only the socket's actions: the REST list carries every historical change, and the newest of those is
  // not news about this session.
  const changed = useMemo(() => latestConstraintAction(live.ownerActions), [live.ownerActions]);
  const info = live.networkInfo ?? (networks.data ? findNetwork(networks.data, name) : undefined) ?? null;
  const unknown = isUnknownNetwork(networks.data, name);
  // The series carries no model of its own; an empty constraint-set list must not be read as legacy.
  const model = networkPricerModel(snapshot, info);
  const networkStatus = useMemo(() => matchingNetworkStatus(apiStatus.data, snapshot, info, name), [apiStatus.data, snapshot, info, name]);
  // A disabled network is left out of /networks and /live, so only /status still knows it.
  const disabled = networkStatus?.status === "disabled";
  const displayName = info?.displayName ?? siteNetwork(name)?.displayName ?? name;

  // A chain-id route (/4663) is valid; once the server confirms the network, move to its name.
  const canonical = canonicalNetworkName(name, live.networkInfo);
  useEffect(() => {
    if (canonical) replaceNetwork(canonical);
  }, [canonical, replaceNetwork]);

  // The single page's section anchors moved to their own pages; an old link is forwarded once.
  useEffect(() => {
    if (current !== "overview") return;
    const target = legacyAnchorHref(name, window.location.hash, window.location.search);
    if (target !== null) router.replace(target);
  }, [current, name, router]);

  const value = useMemo<NetworkShellValue>(
    () => ({
      name,
      info,
      displayName,
      model,
      live,
      smooth,
      snapshot,
      status: live.status,
      actions,
      actionsState: { loading: ownerActions.loading, error: ownerActions.error },
      changed,
      range,
      setRange: setHeroRange,
      history,
      series,
    }),
    [name, info, displayName, model, live, smooth, snapshot, actions, ownerActions.loading, ownerActions.error, changed, range, history, series],
  );

  return (
    <ShellContext.Provider value={value}>
      <div className="mx-auto max-w-page px-4 pb-12 sm:px-6">
        <a
          href="#main-content"
          onClick={(event) => {
            event.preventDefault();
            document.getElementById("main-content")?.focus();
          }}
          className="fixed left-4 top-2 z-50 -translate-y-16 rounded-md bg-surface px-3 py-2 text-sm font-semibold text-ink shadow-lg transition-transform focus:translate-y-0 motion-reduce:transition-none"
        >
          Skip to content
        </a>
        <PageHeader name={name} info={info}>
          <NetworkSwitcher networks={networks.data} current={name} onChange={setNetwork} loading={networks.loading} />
          <HowItWorksLink network={name} className="vw-control px-3 py-1 text-sm text-ink-2 hover:text-ink" />
          <ThemeToggle />
        </PageHeader>

        {/* Sticky from tablet up: on a phone two rows of controls would take a fifth of the screen. */}
        <div className="z-30 -mx-4 bg-page/95 px-4 backdrop-blur md:sticky md:top-0 sm:-mx-6 sm:px-6">
          <PageTabs name={name} current={current} snapshot={snapshot} range={range} />
          <RangeBar range={range} onChange={setHeroRange} status={live.status} loading={series.loading} />
        </div>

        <main id="main-content" tabIndex={-1} className="pt-4">
          {disabled ? (
            <div className="vw-card mb-6 p-4 text-sm text-ink-2">
              Collection is disabled for <span className="num text-ink">{networkStatus?.name ?? name}</span>, so the api serves no live data or history for it. Pick another network from the list above.
            </div>
          ) : unknown ? (
            <div className="vw-card mb-6 p-4 text-sm text-ink-2">
              The api does not know a network called <span className="num text-ink">{name}</span>. Pick one from the list above.
            </div>
          ) : null}
          {live.error ? <div className="mb-4 text-xs text-critical">Live data: {live.error}</div> : null}
          {children}
        </main>

        <div id="data-method" className="scroll-mt-4 md:scroll-mt-28">
          <DataFooter snapshot={snapshot} series={series.data} networkInfo={info} route={name} status={live.status} apiStatus={apiStatus.data} />
        </div>
      </div>
    </ShellContext.Provider>
  );
}

/** A page's lead: its heading, and one line on what it shows. */
export function PageLead({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div className="mb-2">
      <h1 className="text-2xl font-bold tracking-tight text-ink sm:text-3xl">{title}</h1>
      <p className="mt-1 max-w-[65ch] text-sm text-ink-2">{children}</p>
    </div>
  );
}
