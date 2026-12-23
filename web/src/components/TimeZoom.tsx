"use client";

import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, useSyncExternalStore, type MouseEvent, type PointerEvent, type ReactNode } from "react";
import { heroRange, heroRangeOnServer, resetHeroRange, setHeroRange, subscribeHeroRange, type HeroRange } from "@/lib/hero";
import { minWindowFor, MIN_WINDOW_S, parseTimeWindow, timeWindow, windowLabel, type WindowBounds } from "@/lib/timeWindow";
import type { TimeWindow } from "@/types";
import { formatDateTime, formatDuration } from "@/utils/format";

export type TimeDomain = readonly [number, number];

type PlotRect = {
  left: number;
  top: number;
  width: number;
  height: number;
  viewportLeft: number;
  viewportTop: number;
};

type TimeZoomValue = {
  domain: TimeDomain;
  span: number;
  zoomed: boolean;
  mode: "timestamp" | "relative";
  select: (domain: TimeDomain) => void;
  reset: () => void;
};

type Drag = {
  start: number;
  end: number;
  plot: PlotRect;
  pointerId: number;
};

/** The span a drag filtered the page to, and the way back out of it. */
type RangeFilter = { window: WindowBounds | null; reset: () => void };

const TimeZoomContext = createContext<TimeZoomValue | null>(null);

const RangeFilterContext = createContext<RangeFilter | null>(null);

/** A press that travels no further than this is a click, not a selection. */
const MIN_DRAG_PX = 4;

function within(domain: TimeDomain, full: TimeDomain): TimeDomain {
  const from = Math.max(full[0], domain[0]);
  const to = Math.min(full[1], domain[1]);
  return to > from ? [from, to] : full;
}

function numberAttribute(element: Element, name: string): number | null {
  const attribute = element.getAttribute(name);
  if (attribute === null) return null;
  const value = Number(attribute);
  return Number.isFinite(value) ? value : null;
}

function plotRect(surface: HTMLDivElement): PlotRect | null {
  const surfaceBox = surface.getBoundingClientRect();
  if (surfaceBox.width <= 0 || surfaceBox.height <= 0) return null;
  const fallback = { left: 0, top: 0, width: surfaceBox.width, height: surfaceBox.height, viewportLeft: surfaceBox.left, viewportTop: surfaceBox.top };
  const svg = surface.querySelector<SVGSVGElement>("svg.recharts-surface");
  const clip = svg?.querySelector<SVGRectElement>('clipPath[id$="-clip"] > rect');
  if (!svg || !clip) return fallback;
  const svgBox = svg.getBoundingClientRect();
  const viewBox = svg.getAttribute("viewBox")?.split(/\s+/).map(Number);
  const viewLeft = viewBox?.[0] ?? 0;
  const viewTop = viewBox?.[1] ?? 0;
  const viewWidth = viewBox?.[2] ?? numberAttribute(svg, "width");
  const viewHeight = viewBox?.[3] ?? numberAttribute(svg, "height");
  const x = numberAttribute(clip, "x");
  const y = numberAttribute(clip, "y");
  const width = numberAttribute(clip, "width");
  const height = numberAttribute(clip, "height");
  if (viewWidth === null || viewHeight === null || viewWidth <= 0 || viewHeight <= 0 || x === null || y === null || width === null || height === null || width <= 0 || height <= 0) return fallback;
  const scaleX = svgBox.width / viewWidth;
  const scaleY = svgBox.height / viewHeight;
  const viewportLeft = svgBox.left + (x - viewLeft) * scaleX;
  const viewportTop = svgBox.top + (y - viewTop) * scaleY;
  return {
    left: viewportLeft - surfaceBox.left,
    top: viewportTop - surfaceBox.top,
    width: width * scaleX,
    height: height * scaleY,
    viewportLeft,
    viewportTop,
  };
}

function fractionAt(clientX: number, plot: PlotRect): number {
  return Math.max(0, Math.min(1, (clientX - plot.viewportLeft) / plot.width));
}

function drawSelection(selection: HTMLDivElement | null, drag: Drag | null) {
  if (selection === null) return;
  if (drag === null || drag.start === drag.end) {
    selection.style.display = "none";
    return;
  }
  const from = Math.min(drag.start, drag.end);
  const to = Math.max(drag.start, drag.end);
  selection.style.display = "block";
  selection.style.transform = `translate3d(${drag.plot.left + from * drag.plot.width}px, ${drag.plot.top}px, 0) scale3d(${(to - from) * drag.plot.width}, ${drag.plot.height}, 1)`;
}

function validDomain(domain: TimeDomain | null): domain is TimeDomain {
  return domain !== null && Number.isFinite(domain[0]) && Number.isFinite(domain[1]) && domain[1] > domain[0];
}

/**
 * Makes every chart inside select the time range the whole site shows: a drag asks the api for that
 * span, so the totals, tables and lists follow with the axes. `now` makes the domain relative to it, for
 * a live chart whose axis counts back from the present. A page with a range of its own passes `range`,
 * `onSelect` and `onReset`; without them the shared range is what moves.
 */
export function RangeSelection({
  domain,
  now,
  resolution,
  range,
  onSelect = setHeroRange,
  onReset = resetHeroRange,
  children,
}: {
  domain: TimeDomain | null;
  now?: number;
  resolution?: string;
  range?: HeroRange | null;
  onSelect?: (window: TimeWindow) => void;
  onReset?: () => void;
  children: ReactNode;
}) {
  const shared = useSyncExternalStore(subscribeHeroRange, heroRange, heroRangeOnServer);
  const selected = range === undefined ? shared : range;
  const window = useMemo(() => (selected === null ? null : parseTimeWindow(selected)), [selected]);
  const relative = now !== undefined;
  // Read when a drag ends rather than rendered with: the clock moves every frame.
  const origin = useRef(0);
  useEffect(() => {
    origin.current = now ?? 0;
  }, [now]);
  const min = resolution === undefined ? MIN_WINDOW_S : minWindowFor(resolution);
  const valid = validDomain(domain);
  const from = valid ? domain[0] : 0;
  const to = valid ? domain[1] : 0;
  const reset = useCallback(() => {
    if (window !== null) onReset();
  }, [onReset, window]);
  const select = useCallback(
    (dragged: TimeDomain) => {
      const at = origin.current;
      // An axis can run past now, to the end of a round still selling: nothing there can be asked for.
      const latest = relative ? to + at : Math.min(to, Math.ceil(Date.now() / 1000));
      const next = timeWindow([dragged[0] + at, dragged[1] + at], [from + at, latest], Math.max(min, (to - from) / 500));
      if (next !== null) onSelect(next);
    },
    [from, to, min, relative, onSelect],
  );
  const chart = useMemo<TimeZoomValue | null>(
    () => (to > from ? { domain: [from, to], span: to - from, zoomed: false, mode: relative ? "relative" : "timestamp", select, reset } : null),
    [from, to, relative, select, reset],
  );
  const filter = useMemo(() => ({ window, reset }), [window, reset]);
  return (
    <RangeFilterContext value={filter}>
      <TimeZoomContext value={chart}>{children}</TimeZoomContext>
    </RangeFilterContext>
  );
}

/** Zooms the axes inside it and nothing else, for a chart whose data has no history to filter. */
export function TimeZoomProvider({ domain, mode = "timestamp", children }: { domain: TimeDomain | null; mode?: "timestamp" | "relative"; children: ReactNode }) {
  const [selected, setSelected] = useState<TimeDomain | null>(null);
  const valid = validDomain(domain);
  const fullFrom = valid ? domain[0] : 0;
  const fullTo = valid ? domain[1] : 1;
  const full = useMemo<TimeDomain>(() => [fullFrom, fullTo], [fullFrom, fullTo]);
  const bounded = selected === null ? null : within(selected, [fullFrom, fullTo]);
  const visibleFrom = bounded === null ? fullFrom : bounded[0];
  const visibleTo = bounded === null ? fullTo : bounded[1];
  const visible = useMemo<TimeDomain>(() => [visibleFrom, visibleTo], [visibleFrom, visibleTo]);

  const reset = useCallback(() => {
    setSelected(null);
  }, []);
  const select = useCallback(
    (next: TimeDomain) => {
      const bounded = within(next, visible);
      if (bounded[1] - bounded[0] >= (visible[1] - visible[0]) / 500) setSelected(bounded);
    },
    [visible],
  );
  const value = useMemo<TimeZoomValue>(
    () => ({ domain: visible, span: visible[1] - visible[0], zoomed: visible[0] > full[0] || visible[1] < full[1], mode, select, reset }),
    [full, mode, reset, select, visible],
  );

  return <TimeZoomContext value={valid ? value : null}>{children}</TimeZoomContext>;
}

export function useTimeZoomChart(): TimeZoomValue | null {
  return useContext(TimeZoomContext);
}

export function TimeZoomSurface({ zoom, children }: { zoom: TimeZoomValue | null; children: ReactNode }) {
  const selection = useRef<HTMLDivElement>(null);
  const drag = useRef<Drag | null>(null);

  const begin = useCallback(
    (event: PointerEvent<HTMLDivElement>) => {
      if (event.button !== 0 || zoom === null) return;
      const plot = plotRect(event.currentTarget);
      if (plot === null || event.clientX < plot.viewportLeft || event.clientX > plot.viewportLeft + plot.width || event.clientY < plot.viewportTop || event.clientY > plot.viewportTop + plot.height) return;
      event.preventDefault();
      event.stopPropagation();
      event.currentTarget.setPointerCapture?.(event.pointerId);
      const at = fractionAt(event.clientX, plot);
      drag.current = { start: at, end: at, plot, pointerId: event.pointerId };
      drawSelection(selection.current, drag.current);
    },
    [zoom],
  );
  const move = useCallback((event: PointerEvent<HTMLDivElement>) => {
    if (drag.current === null || event.pointerId !== drag.current.pointerId) return;
    event.preventDefault();
    event.stopPropagation();
    drag.current.end = fractionAt(event.clientX, drag.current.plot);
    drawSelection(selection.current, drag.current);
  }, []);
  const finish = useCallback(
    (event: PointerEvent<HTMLDivElement>) => {
      const current = drag.current;
      if (current === null || zoom === null || event.pointerId !== current.pointerId) return;
      event.preventDefault();
      event.stopPropagation();
      current.end = fractionAt(event.clientX, current.plot);
      drag.current = null;
      drawSelection(selection.current, null);
      event.currentTarget.releasePointerCapture?.(event.pointerId);
      const from = Math.min(current.start, current.end);
      const to = Math.max(current.start, current.end);
      if ((to - from) * current.plot.width < MIN_DRAG_PX) return;
      zoom.select([zoom.domain[0] + from * zoom.span, zoom.domain[0] + to * zoom.span]);
    },
    [zoom],
  );
  const cancel = useCallback((event: PointerEvent<HTMLDivElement>) => {
    if (drag.current === null || event.pointerId !== drag.current.pointerId) return;
    event.preventDefault();
    event.stopPropagation();
    drag.current = null;
    drawSelection(selection.current, null);
    event.currentTarget.releasePointerCapture?.(event.pointerId);
  }, []);
  const guardMouse = useCallback((event: MouseEvent<HTMLDivElement>) => {
    if (drag.current === null) return;
    event.preventDefault();
    event.stopPropagation();
  }, []);
  const reset = useCallback(
    (event: MouseEvent<HTMLDivElement>) => {
      if (zoom === null) return;
      event.preventDefault();
      event.stopPropagation();
      drag.current = null;
      drawSelection(selection.current, null);
      zoom.reset();
    },
    [zoom],
  );

  return (
    <div
      className={`relative h-full w-full ${zoom ? "cursor-crosshair touch-pan-y select-none" : ""}`}
      onPointerDownCapture={begin}
      onPointerMoveCapture={move}
      onPointerUpCapture={finish}
      onPointerCancelCapture={cancel}
      onMouseDownCapture={guardMouse}
      onMouseMoveCapture={guardMouse}
      onDoubleClickCapture={reset}
    >
      {children}
      <div
        ref={selection}
        data-time-zoom-selection=""
        aria-hidden="true"
        className="pointer-events-none absolute left-0 top-0 z-10 hidden h-px w-px origin-top-left"
        style={{ background: "color-mix(in srgb, var(--accent-2) 20%, transparent)", willChange: "transform" }}
      />
    </div>
  );
}

function relativeTime(value: number): string {
  return value >= 0 ? "now" : `${formatDuration(Math.abs(value))} ago`;
}

const RESET_CLASS = "vw-control flex-none px-2.5 py-1 text-xs text-ink-2 hover:text-ink";

/** The span the page is filtered to and the way back, or nothing when it shows a whole range. `announce` is
 * for one copy per page: several would each read the same change out. */
export function SelectedWindow({ window, onReset, announce = false }: { window: WindowBounds | null; onReset: () => void; announce?: boolean }) {
  if (window === null) return null;
  return (
    <>
      <span role={announce ? "status" : undefined} className="text-xs text-ink-3">
        Showing <span className="num text-ink-2">{windowLabel(window)}</span> ({formatDuration(window.to - window.from)})
      </span>
      <button type="button" className={RESET_CLASS} onClick={onReset}>
        Reset selection
      </button>
    </>
  );
}

export function TimeZoomControls({ className = "", announce = false }: { className?: string; announce?: boolean }) {
  const zoom = useContext(TimeZoomContext);
  const filter = useContext(RangeFilterContext);
  if (filter !== null) {
    return (
      <div className={`flex flex-wrap items-center justify-between gap-2 text-xs text-ink-3 ${className}`}>
        {filter.window === null ? <span>Drag across a time chart to filter every chart and figure to that time.</span> : <SelectedWindow window={filter.window} onReset={filter.reset} announce={announce} />}
      </div>
    );
  }
  if (zoom === null) return null;
  const from = zoom.mode === "relative" ? relativeTime(zoom.domain[0]) : formatDateTime(zoom.domain[0]);
  const to = zoom.mode === "relative" ? relativeTime(zoom.domain[1]) : formatDateTime(zoom.domain[1]);
  return (
    <div className={`flex flex-wrap items-center justify-between gap-2 text-xs text-ink-3 ${className}`}>
      {zoom.zoomed ? (
        <span role="status">
          Viewing <span className="num text-ink-2">{from}</span> to <span className="num text-ink-2">{to}</span> ({formatDuration(zoom.span)})
        </span>
      ) : (
        <span>Drag across a time chart to zoom into a timeframe.</span>
      )}
      {zoom.zoomed ? (
        <button type="button" className={RESET_CLASS} onClick={zoom.reset}>
          Reset zoom
        </button>
      ) : null}
    </div>
  );
}
