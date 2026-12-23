import { renderHook, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { FastFeedSeries } from "@/types";
import type { ApiState } from "./useApi";

const getFastFeed = vi.fn();
vi.mock("@/lib/api/activity", () => ({ getFastFeed: (...args: unknown[]) => getFastFeed(...args) }));

import { useFastFeed } from "./useFastFeed";
import { useKept } from "./useKept";

describe("useFastFeed", () => {
  afterEach(() => getFastFeed.mockReset());

  it("fetches the range for the network, and nothing without one", async () => {
    const series: FastFeedSeries = { range: "7d", fastFeed: null };
    getFastFeed.mockResolvedValue(series);
    const { result } = renderHook(() => useFastFeed("robinhood", "7d"));
    await waitFor(() => expect(result.current.data).toBe(series));
    expect(getFastFeed).toHaveBeenCalledWith("robinhood", "7d", expect.objectContaining({ signal: expect.any(AbortSignal) }));
    getFastFeed.mockClear();
    renderHook(() => useFastFeed(null, "7d"));
    expect(getFastFeed).not.toHaveBeenCalled();
  });
});

describe("useKept", () => {
  it("keeps a network's last data while the next loads, and never shows another network's", () => {
    const state = (data: string | null): ApiState<string> => ({ data, error: null, loading: data === null, updatedAt: null, refresh: () => {} });
    const { result, rerender } = renderHook(({ network, data }) => useKept(network, state(data)), { initialProps: { network: "a", data: "day" as string | null } });
    rerender({ network: "a", data: null });
    expect(result.current).toEqual({ series: "day", loading: true, error: null });
    rerender({ network: "b", data: null });
    expect(result.current.series).toBeNull();
  });
});
