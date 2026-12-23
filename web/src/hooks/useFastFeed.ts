"use client";

import { useCallback } from "react";
import { getFastFeed } from "@/lib/api/activity";
import type { ActivityRange, FastFeedSeries } from "@/types";
import { useApi, type ApiState } from "./useApi";
import { SERIES_REFETCH_MS } from "./useSeries";

/** The ticket history of a range. Every one refetches, a settled selection too: what a seat costs is always up to now. */
export function useFastFeed(network: string | null, range: ActivityRange): ApiState<FastFeedSeries> {
  const fetcher = useCallback((signal: AbortSignal) => getFastFeed(network ?? "", range, { signal }), [network, range]);
  return useApi<FastFeedSeries>(network === null ? null : `${network}:fast-feed:${range}`, fetcher, { refetchMs: SERIES_REFETCH_MS });
}
