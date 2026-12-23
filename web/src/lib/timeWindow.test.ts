import { describe, expect, it } from "vitest";
import type { Series } from "@/types";
import { answersRange, clipSeries, isTimeWindow, minWindowFor, parseTimeWindow, rangeQuery, timeWindow, windowLabel } from "./timeWindow";

const at = (day: number, hour: number, minute: number, second = 0) => new Date(2026, 11, day, hour, minute, second).getTime() / 1000;

describe("time windows", () => {
  it("reads only a forward span of whole seconds", () => {
    expect(parseTimeWindow("100..200")).toEqual({ from: 100, to: 200 });
    for (const bad of ["200..100", "100..100", "-1..5", "1.5..2", "100", "24h", "a..b", "100..200 "]) expect(isTimeWindow(bad)).toBe(false);
  });

  it("asks for a name or for bounds, and holds a selection to its answer", () => {
    expect(rangeQuery("7d")).toEqual({ range: "7d" });
    expect(rangeQuery("100..200")).toEqual({ from: 100, to: 200 });
    expect(answersRange("7d", { range: "7d" })).toEqual({ range: "7d" });
    expect(answersRange("100..200", { range: "custom" })).toEqual({ range: "custom" });
    expect(() => answersRange("100..200", { range: "1h" })).toThrow();
  });

  it("covers what was dragged in whole seconds, no narrower than the minimum and never outside the chart", () => {
    expect(timeWindow([100.4, 199.2], [0, 1000], 5)).toBe("100..200");
    expect(timeWindow([500, 501], [0, 1000], 60)).toBe("471..531");
    expect(timeWindow([0, 1], [0, 1000], 60)).toBe("0..60");
    expect(timeWindow([999, 1000], [0, 1000], 60)).toBe("940..1000");
    expect(timeWindow([10, 20], [0, 60], 60)).toBeNull();
    expect(minWindowFor("1m")).toBe(300);
    expect(minWindowFor("1s")).toBe(5);
  });

  it("names a day once, and the seconds only of a short span", () => {
    expect(windowLabel({ from: at(3, 14, 5), to: at(3, 15, 20) })).toBe("2026-12-03 14:05 to 15:20");
    expect(windowLabel({ from: at(3, 23, 0), to: at(4, 1, 0) })).toBe("2026-12-03 23:00 to 2026-12-04 01:00");
    expect(windowLabel({ from: at(3, 14, 5, 7), to: at(3, 14, 6, 9) })).toBe("2026-12-03 14:05:07 to 14:06:09");
  });

  it("cuts a series to whole buckets inside the span, or not at all", () => {
    const action = (t: number) => ({ block: t, at: new Date(t * 1000).toISOString() }) as Series["ownerActions"][number];
    const series = { range: "24h", resolution: "1m", from: 0, to: 600, constraintSets: [], ownerActions: [action(90), action(400)], points: [0, 60, 120, 180, 240, 300].map((t) => ({ t })) } as unknown as Series;
    const clipped = clipSeries(series, { from: 70, to: 290 });
    expect(clipped?.points.map((p) => p.t)).toEqual([120, 180]);
    expect(clipped).toMatchObject({ range: "custom", from: 70, to: 290 });
    expect(clipped?.ownerActions).toHaveLength(1);
    expect(clipSeries(series, { from: 70, to: 601 })).toBeNull();
    expect(clipSeries(series, { from: 70, to: 200 })).toBeNull();
  });
});
