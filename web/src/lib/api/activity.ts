import type { ActivityRange, ActivitySeries } from "@/types";
import { answersRange, rangeQuery } from "@/lib/timeWindow";
import { request, type RequestOptions } from "./core";
import { SERIES_RANGES } from "./series";

export const ACTIVITY_RANGES = SERIES_RANGES;

/** Tips, transactions and Fast Feed sales over a range, one point per step. */
export function getActivity(network: string, range: ActivityRange, options: RequestOptions = {}): Promise<ActivitySeries> {
  return request<ActivitySeries>(`/networks/${encodeURIComponent(network)}/activity`, {
    ...options,
    query: { ...options.query, ...rangeQuery(range) },
  }).then((series) => answersRange(range, series));
}
