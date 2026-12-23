"use client";

import { useCallback } from "react";
import { getFastFeed } from "@/lib/api/activity";
import type { ActivityRange, FastFeedSeries } from "@/types";
import { ACTIVITY_REFETCH_MS } from "./useActivity";
import { useApi, type ApiState } from "./useApi";

/** The ticket history of a range. Every range refetches: each ends with the round still selling. */
export function useFastFeed(network: string | null, range: ActivityRange): ApiState<FastFeedSeries> {
  const fetcher = useCallback((signal: AbortSignal) => getFastFeed(network ?? "", range, { signal }), [network, range]);
  return useApi<FastFeedSeries>(network === null ? null : `${network}:fast-feed:${range}`, fetcher, { refetchMs: ACTIVITY_REFETCH_MS });
}
