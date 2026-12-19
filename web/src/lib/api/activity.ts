import type { ActivityRange, ActivitySeries } from "@/types";
import { request, type RequestOptions } from "./core";

export const ACTIVITY_RANGES: readonly ActivityRange[] = ["1h", "24h", "7d", "30d", "90d"];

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
