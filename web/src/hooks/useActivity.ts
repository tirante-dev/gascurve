"use client";

import { useCallback } from "react";
import { getActivity } from "@/lib/api/activity";
import type { ActivityRange, ActivitySeries } from "@/types";
import { useApi, type ApiState } from "./useApi";

export const ACTIVITY_REFETCH_MS = 60_000;

/** The ranges whose newest step fills while the page is open. */
export function activityRefetchMs(range: ActivityRange): number {
  return range === "1h" || range === "24h" ? ACTIVITY_REFETCH_MS : 0;
}

/** The activity history of a range. A null network fetches nothing. */
export function useActivity(network: string | null, range: ActivityRange): ApiState<ActivitySeries> {
  const fetcher = useCallback((signal: AbortSignal) => getActivity(network ?? "", range, { signal }), [network, range]);
  return useApi<ActivitySeries>(network === null ? null : `${network}:activity:${range}`, fetcher, { refetchMs: activityRefetchMs(range) });
}
