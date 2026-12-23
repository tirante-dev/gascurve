import type { ActivityRange, ActivitySeries, FastFeedSeries } from "@/types";
import { request, type RequestOptions } from "./core";
import { SERIES_RANGES } from "./series";

export const ACTIVITY_RANGES: readonly ActivityRange[] = SERIES_RANGES;

export function isActivityRange(value: string): value is ActivityRange {
  return (ACTIVITY_RANGES as readonly string[]).includes(value);
}

/** Tips, transactions and Fast Feed sales over a range, one point per step. */
export function getActivity(network: string, range: ActivityRange, options: RequestOptions = {}): Promise<ActivitySeries> {
  return request<ActivitySeries>(`/networks/${encodeURIComponent(network)}/activity`, {
    ...options,
    query: { ...options.query, range },
  });
}

/** Fast Feed ticket sales round by round over a range, with who bought them. */
export function getFastFeed(network: string, range: ActivityRange, options: RequestOptions = {}): Promise<FastFeedSeries> {
  return request<FastFeedSeries>(`/networks/${encodeURIComponent(network)}/fast-feed`, {
    ...options,
    query: { ...options.query, range },
  });
}
