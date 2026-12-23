"use client";

import { useCallback } from "react";
import { getActivity } from "@/lib/api/activity";
import { refetchIntervalFor } from "./useSeries";
import type { ActivityRange, ActivitySeries } from "@/types";
import { useApi, type ApiState } from "./useApi";

/** The activity history of a range. A null network fetches nothing. */
export function useActivity(network: string | null, range: ActivityRange): ApiState<ActivitySeries> {
  const fetcher = useCallback((signal: AbortSignal) => getActivity(network ?? "", range, { signal }), [network, range]);
  return useApi<ActivitySeries>(network === null ? null : `${network}:activity:${range}`, fetcher, { refetchMs: refetchIntervalFor(range) });
}
