import { fireEvent, render, screen } from "@testing-library/react";
import { memo, useState } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { heroRange, setHeroRange } from "@/lib/hero";
import { RangeSelection, TimeZoomControls, TimeZoomProvider, TimeZoomSurface, useTimeZoomChart } from "./TimeZoom";

function Driver({ renders, onChartMove }: { renders?: () => void; onChartMove?: () => void }) {
  const zoom = useTimeZoomChart();
  renders?.();
  if (zoom === null) return <span>no zoom</span>;
  return (
    <>
      <output>{zoom.domain.join(":")}</output>
      <TimeZoomSurface zoom={zoom}>
        <div data-testid="chart" onMouseMove={onChartMove} />
      </TimeZoomSurface>
    </>
  );
}

function chartSurface(): HTMLDivElement {
  const surface = screen.getByTestId("chart").parentElement;
  if (!(surface instanceof HTMLDivElement)) throw new Error("chart surface missing");
  vi.spyOn(surface, "getBoundingClientRect").mockReturnValue({
    x: 0,
    y: 0,
    left: 0,
    top: 0,
    right: 100,
    bottom: 100,
    width: 100,
    height: 100,
    toJSON: () => ({}),
  });
  return surface;
}

function drag(surface: HTMLDivElement, from: number, to: number, button = 0) {
  fireEvent.pointerDown(surface, { button, pointerId: 1, clientX: from, clientY: 50 });
  fireEvent.pointerMove(surface, { pointerId: 1, clientX: to, clientY: 50 });
  fireEvent.pointerUp(surface, { pointerId: 1, clientX: to, clientY: 50 });
}

describe("TimeZoom", () => {
  it("selects, describes, and resets a timeframe", () => {
    render(
      <TimeZoomProvider domain={[-100, 0]} mode="relative">
        <TimeZoomControls />
        <Driver />
      </TimeZoomProvider>,
    );
    expect(screen.getByText("Drag across a time chart to zoom into a timeframe.")).toBeInTheDocument();
    expect(screen.getByText("-100:0")).toBeInTheDocument();

    drag(chartSurface(), 20, 80);
    expect(screen.getByText("-80:-20")).toBeInTheDocument();
    expect(screen.getByText(/Viewing/)).toHaveTextContent("1.3 min ago to 20 s ago (1 min)");

    fireEvent.click(screen.getByRole("button", { name: "Reset zoom" }));
    expect(screen.getByText("-100:0")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Reset zoom" })).toBeNull();
  });

  it("ignores a non-primary drag and supports the chart's double-click reset", () => {
    render(
      <TimeZoomProvider domain={[0, 100]}>
        <Driver />
      </TimeZoomProvider>,
    );
    const surface = chartSurface();
    drag(surface, 10, 90, 1);
    expect(screen.getByText("0:100")).toBeInTheDocument();
    drag(surface, 10, 90);
    expect(screen.getByText("10:90")).toBeInTheDocument();
    fireEvent.doubleClick(surface);
    expect(screen.getByText("0:100")).toBeInTheDocument();
  });

  it("keeps pointer-move previews out of chart state", () => {
    const renders = vi.fn();
    const chartMoves = vi.fn();
    render(
      <TimeZoomProvider domain={[0, 100]}>
        <Driver renders={renders} onChartMove={chartMoves} />
      </TimeZoomProvider>,
    );
    const surface = chartSurface();
    expect(renders).toHaveBeenCalledTimes(1);
    fireEvent.pointerDown(surface, { button: 0, pointerId: 1, clientX: 20, clientY: 50 });
    fireEvent.pointerMove(surface, { pointerId: 1, clientX: 40, clientY: 50 });
    fireEvent.pointerMove(surface, { pointerId: 1, clientX: 60, clientY: 50 });
    fireEvent.pointerMove(surface, { pointerId: 1, clientX: 80, clientY: 50 });
    fireEvent.mouseMove(screen.getByTestId("chart"), { clientX: 80, clientY: 50 });
    expect(renders).toHaveBeenCalledTimes(1);
    expect(chartMoves).not.toHaveBeenCalled();
    expect(screen.getByText("0:100")).toBeInTheDocument();
    const selection = surface.querySelector<HTMLElement>("[aria-hidden=true]");
    expect(selection?.style.transform).toMatch(/^translate3d\(20px, 0px, 0(?:px)?\) scale3d\(60(?:\.\d+)?, 100, 1\)$/);
    fireEvent.pointerUp(surface, { pointerId: 1, clientX: 80, clientY: 50 });
    expect(renders).toHaveBeenCalledTimes(2);
    expect(screen.getByText("20:80")).toBeInTheDocument();
  });

  // A zoomed provider that hands out a fresh domain each render re-renders every
  // memoised chart on the frame clock, which is what made zoomed charts crawl.
  it("holds the context value still while a zoomed parent re-renders", () => {
    const chart = vi.fn();
    const Chart = memo(function Chart() {
      chart();
      const zoom = useTimeZoomChart();
      if (zoom === null) return <span>no zoom</span>;
      return (
        <TimeZoomSurface zoom={zoom}>
          <div data-testid="chart" />
        </TimeZoomSurface>
      );
    });
    function Frame() {
      const [tick, setTick] = useState(0);
      return (
        <TimeZoomProvider domain={[0, 100]}>
          <button type="button" onClick={() => setTick(tick + 1)}>
            frame
          </button>
          <Chart />
        </TimeZoomProvider>
      );
    }
    render(<Frame />);
    const frame = screen.getByRole("button", { name: "frame" });
    drag(chartSurface(), 20, 80);
    chart.mockClear();
    fireEvent.click(frame);
    fireEvent.click(frame);
    expect(chart).not.toHaveBeenCalled();
  });

  it("does not offer zoom for an empty domain", () => {
    render(
      <TimeZoomProvider domain={null}>
        <TimeZoomControls />
        <Driver />
      </TimeZoomProvider>,
    );
    expect(screen.getByText("no zoom")).toBeInTheDocument();
    expect(screen.queryByText(/Drag across/)).toBeNull();
  });
});

describe("RangeSelection", () => {
  beforeEach(() => setHeroRange("24h"));

  it("filters the shared range to the dragged span, narrows it again and resets to the range it was made in", () => {
    const { rerender } = render(
      <RangeSelection domain={[1000, 2000]}>
        <TimeZoomControls />
        <Driver />
      </RangeSelection>,
    );
    expect(screen.getByText(/Drag across a time chart to filter/)).toBeInTheDocument();
    const surface = chartSurface();
    drag(surface, 20, 60);
    expect(heroRange()).toBe("1200..1600");
    expect(screen.getByText(/Showing/)).toHaveTextContent("(6.7 min)");

    rerender(
      <RangeSelection domain={[1200, 1600]}>
        <TimeZoomControls />
        <Driver />
      </RangeSelection>,
    );
    drag(surface, 0, 50);
    expect(heroRange()).toBe("1200..1400");
    fireEvent.click(screen.getByRole("button", { name: "Reset selection" }));
    expect(heroRange()).toBe("24h");
  });

  it("takes neither a click nor a double click on an unfiltered chart for a selection", () => {
    render(
      <RangeSelection domain={[1000, 2000]}>
        <Driver />
      </RangeSelection>,
    );
    const surface = chartSurface();
    drag(surface, 20, 22);
    fireEvent.doubleClick(surface);
    expect(heroRange()).toBe("24h");
    drag(surface, 20, 60);
    fireEvent.doubleClick(surface);
    expect(heroRange()).toBe("24h");
  });

  it("never selects past now on an axis that runs on to the end of a round", () => {
    const now = Math.ceil(Date.now() / 1000);
    render(
      <RangeSelection domain={[now - 10_000, now + 10_000]}>
        <Driver />
      </RangeSelection>,
    );
    drag(chartSurface(), 25, 90);
    const [from, to] = heroRange().split("..").map(Number);
    expect(from).toBeGreaterThanOrEqual(now - 5_001);
    expect(from).toBeLessThan(now - 4_990);
    expect(to).toBeGreaterThanOrEqual(now);
    expect(to).toBeLessThan(now + 30);
  });

  it("pins a live chart to the clock at the end of the drag", () => {
    setHeroRange("live");
    const at = (now: number) => (
      <RangeSelection domain={[-100, 0]} now={now}>
        <Driver />
      </RangeSelection>
    );
    const { rerender } = render(at(5000));
    const surface = chartSurface();
    fireEvent.pointerDown(surface, { button: 0, pointerId: 1, clientX: 20, clientY: 50 });
    rerender(at(5002));
    fireEvent.pointerUp(surface, { pointerId: 1, clientX: 60, clientY: 50 });
    expect(heroRange()).toBe("4922..4962");
  });

  it("drives a page's own range when given one, and leaves the shared range alone", () => {
    const onSelect = vi.fn();
    const onReset = vi.fn();
    render(
      <RangeSelection domain={[0, 100_000]} resolution="1m" range="100..100000" onSelect={onSelect} onReset={onReset}>
        <TimeZoomControls />
        <Driver />
      </RangeSelection>,
    );
    const surface = chartSurface();
    drag(surface, 50, 54);
    expect(onSelect).toHaveBeenCalledWith("50000..54000");
    fireEvent.click(screen.getByRole("button", { name: "Reset selection" }));
    expect(onReset).toHaveBeenCalledTimes(1);
    expect(heroRange()).toBe("24h");
  });
});
