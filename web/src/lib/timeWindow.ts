// A span of time the reader dragged out on a chart. It is one more value of the shared range, spelled
// `from..to` in unix seconds, so everything that carries a range (the store, the address bar, the tabs,
// the enlarge links, a fetch's key) carries a selection with no second piece of state to keep in step.

import type { NamedRange, Series, TimeWindow } from "@/types";
import { formatClock, formatDay } from "@/utils/format";
import { bucketSeconds } from "./gaps";

export type WindowBounds = { from: number; to: number };

const WINDOW_PATTERN = /^(\d{1,12})\.\.(\d{1,12})$/;

export function parseTimeWindow(value: string): WindowBounds | null {
  const match = WINDOW_PATTERN.exec(value);
  if (match === null) return null;
  const from = Number(match[1]);
  const to = Number(match[2]);
  return to > from ? { from, to } : null;
}

export function isTimeWindow(value: string): value is TimeWindow {
  return parseTimeWindow(value) !== null;
}

/** The query an endpoint takes for a range: its name, or the bounds of a selection. */
export function rangeQuery(range: NamedRange | TimeWindow): { range?: string; from?: number; to?: number } {
  return parseTimeWindow(range) ?? { range };
}

/**
 * The response, or an error when a selection was answered with something else: an api older than the
 * parameters ignores them and serves its default range, which must not be drawn as the selection.
 */
export function answersRange<T extends { range: string }>(range: NamedRange | TimeWindow, response: T): T {
  if (isTimeWindow(range) && response.range !== "custom") throw new Error("the api does not serve selected time ranges yet");
  return response;
}

/** The narrowest selection. Below it a chart has too few points to draw a line through. */
export const MIN_WINDOW_S = 5;

/** The same over history, where the finest stored bucket is a minute wide. */
export const MIN_HISTORY_WINDOW_S = 300;

/**
 * A dragged span as a selection: whole seconds, at least `min` wide about its own middle, and inside
 * `full`, the span the chart was showing. Null when the chart itself is no wider than that.
 */
export function timeWindow(dragged: readonly [number, number], full: readonly [number, number], min: number): TimeWindow | null {
  const low = Math.floor(full[0]);
  const high = Math.ceil(full[1]);
  if (high - low <= min) return null;
  let from = Math.floor(dragged[0]);
  let to = Math.ceil(dragged[1]);
  if (to - from < min) {
    from = Math.round((dragged[0] + dragged[1] - min) / 2);
    to = from + min;
  }
  from = Math.max(low, Math.min(from, high - min));
  to = Math.min(high, Math.max(to, from + min));
  return `${from}..${to}`;
}

/** The narrowest selection a chart drawing this resolution offers. */
export function minWindowFor(resolution: string): number {
  return bucketSeconds(resolution) >= 60 ? MIN_HISTORY_WINDOW_S : MIN_WINDOW_S;
}

/** A selection in local time: the day once when it starts and ends on the same one, seconds when it is short. */
export function windowLabel({ from, to }: WindowBounds): string {
  const seconds = to - from < 600;
  const [startDay, endDay] = [formatDay(from), formatDay(to)];
  return `${startDay} ${formatClock(from, seconds)} to ${startDay === endDay ? "" : `${endDay} `}${formatClock(to, seconds)}`;
}

/**
 * The part of a loaded series inside a selection, to draw while the api answers for the selection
 * itself, or null when the series does not reach across it. Buckets the edges cut are left out, so no
 * total counts gas from outside, and the exact figures replace these when they arrive.
 */
export function clipSeries(series: Series, { from, to }: WindowBounds): Series | null {
  if (series.from > from || series.to < to) return null;
  const width = bucketSeconds(series.resolution, series.points);
  const points = series.points.filter((p) => p.t >= from && p.t + width <= to);
  if (points.length < 2) return null;
  const inside = (at: string) => Date.parse(at) >= from * 1000 && Date.parse(at) < to * 1000;
  return { ...series, range: "custom", from, to, points, ownerActions: series.ownerActions.filter((a) => inside(a.at)) };
}
