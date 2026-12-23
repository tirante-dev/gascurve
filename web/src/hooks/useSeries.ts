"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { getSeries } from "@/lib/api/series";
import { clipSeries, parseTimeWindow } from "@/lib/timeWindow";
import type { NamedRange, OwnerAction, Series, SeriesRange } from "@/types";
import { useApi, type ApiState } from "./useApi";

export const SERIES_REFETCH_MS = 60_000;

/** How long after a selection ends its last bucket can still be filling, or a gap in it closing. */
const WINDOW_SETTLES_S = 300;

/** Ranges short enough that new buckets arrive while the page is open, and a selection that ends about now. */
export function refetchIntervalFor(range: SeriesRange): number {
  const window = parseTimeWindow(range);
  if (window !== null) return Date.now() / 1000 - window.to < WINDOW_SETTLES_S ? SERIES_REFETCH_MS : 0;
  return range === "1h" || range === "24h" ? SERIES_REFETCH_MS : 0;
}

/** One key per (network, range): the two views that may ask for the same range share it. */
export function seriesKey(network: string, range: SeriesRange): string {
  return `${network}:${range}`;
}

/** One in-flight request, the controller that can cancel it, and how many views are waiting on it. */
type Shared = { promise: Promise<Series>; controller: AbortController; consumers: number; settled: boolean };

/** The request in flight for each key, so a second asker joins it instead of starting another. */
const inFlight = new Map<string, Shared>();

/** Forgets any request still in flight. Nothing is cached, so this only ever costs an extra fetch. */
export function resetSharedSeries(): void {
  inFlight.clear();
}

/**
 * The Series for (network, range), sharing one request with whoever else is asking for the same one: the
 * hero's chart and the history section mount and refetch together. Nothing is held after the request
 * settles, so no view is handed a stale range. One caller's abort never cancels the fetch another is
 * waiting on: consumers are counted per key against a shared controller, so rapid range switching no
 * longer leaves an abandoned request per visited key running through its timeout and two retries.
 */
export function fetchSharedSeries(network: string, range: SeriesRange, signal?: AbortSignal): Promise<Series> {
  const key = seriesKey(network, range);
  let entry = inFlight.get(key);
  if (entry === undefined) {
    const controller = new AbortController();
    const started: Shared = { promise: getSeries(network, range, { signal: controller.signal }), controller, consumers: 0, settled: false };
    const done = () => {
      started.settled = true;
      if (inFlight.get(key) === started) inFlight.delete(key);
    };
    started.promise.then(done, done);
    inFlight.set(key, started);
    entry = started;
  }
  const shared = entry;
  shared.consumers += 1;
  let released = false;
  const release = () => {
    if (released) return;
    released = true;
    signal?.removeEventListener("abort", release);
    shared.consumers -= 1;
    if (shared.consumers > 0 || shared.settled) return;
    // Nobody is waiting on this request any more.
    if (inFlight.get(key) === shared) inFlight.delete(key);
    shared.controller.abort();
  };
  shared.promise.then(release, release);
  signal?.addEventListener("abort", release);
  return shared.promise;
}

/** The last series that loaded, and the last of a named range, which a selection is made in and reset to. */
type Held = { network: string; last: Series; named: Series | null };

function standIn(held: Held | null, network: string | null, range: SeriesRange | null): Series | null {
  if (held === null || held.network !== network || range === null) return null;
  const window = parseTimeWindow(range);
  if (window === null) return held.named?.range === (range as NamedRange) ? held.named : null;
  return clipSeries(held.last, window) ?? (held.named === null ? null : clipSeries(held.named, window));
}

/**
 * The bucketed history of a range. A null network or range fetches nothing and reads as empty. While a
 * selection loads, the series it was dragged on stands in, cut to the selection, and resetting shows
 * the range it was made in, so neither empties the page under the reader. `loading` is true throughout.
 */
export function useSeries(network: string | null, range: SeriesRange | null): ApiState<Series> {
  const fetcher = useCallback((signal: AbortSignal) => fetchSharedSeries(network ?? "", range ?? "1h", signal), [network, range]);
  const state = useApi<Series>(network !== null && range !== null ? seriesKey(network, range) : null, fetcher, { refetchMs: range === null ? 0 : refetchIntervalFor(range) });
  const [held, setHeld] = useState<Held | null>(null);
  const loaded = state.data;
  if (loaded !== null && network !== null && (held?.last !== loaded || held.network !== network)) {
    const named = held?.network === network ? held.named : null;
    setHeld({ network, last: loaded, named: loaded.range === "custom" ? named : loaded });
  }
  const data = useMemo(() => loaded ?? standIn(held, network, range), [loaded, held, network, range]);
  return useMemo(() => ({ ...state, data }), [state, data]);
}

/**
 * Refreshes a series whenever an owner action arrives over the socket. A pricing call changes what a
 * whole range means, the set its points belong to and the markers drawn over them, and the 30d and
 * all-time ranges have no interval of their own: without this they would keep the constraint set that
 * was in force when the page loaded until the reader switched range.
 */
export function useRefreshOnOwnerAction(actions: readonly OwnerAction[], refresh: () => void): void {
  const newest = actions.length > 0 ? `${actions[0].block}:${actions[0].txHash}` : "";
  const seen = useRef(newest);
  useEffect(() => {
    if (newest === seen.current) return;
    seen.current = newest;
    if (newest === "") return;
    refresh();
  }, [newest, refresh]);
}
