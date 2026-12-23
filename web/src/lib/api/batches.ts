import type { BatchSeries, SeriesRange } from "@/types";
import { answersRange, rangeQuery } from "@/lib/timeWindow";
import { request, type RequestOptions } from "./core";
import { orderPoints } from "./order";

export function getBatches(network: string, range: SeriesRange, options: RequestOptions = {}): Promise<BatchSeries> {
  return request<BatchSeries>(`/networks/${encodeURIComponent(network)}/batches`, {
    ...options,
    query: { ...options.query, ...rangeQuery(range) },
  }).then((series) => orderPoints(answersRange(range, series)));
}
