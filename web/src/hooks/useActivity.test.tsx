import { renderHook, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { ActivitySeries } from "@/types";

const getActivity = vi.fn();
vi.mock("@/lib/api/activity", () => ({ getActivity: (...args: unknown[]) => getActivity(...args) }));

import { ACTIVITY_REFETCH_MS, activityRefetchMs, useActivity } from "./useActivity";

const series = { range: "7d", points: [] } as unknown as ActivitySeries;

describe("useActivity", () => {
  afterEach(() => getActivity.mockReset());

  it("refetches only the ranges whose newest step is still filling", () => {
    expect(activityRefetchMs("1h")).toBe(ACTIVITY_REFETCH_MS);
    expect(activityRefetchMs("24h")).toBe(ACTIVITY_REFETCH_MS);
    expect(activityRefetchMs("7d")).toBe(0);
    expect(activityRefetchMs("90d")).toBe(0);
  });

  it("fetches the range for the network", async () => {
    getActivity.mockResolvedValue(series);
    const { result } = renderHook(() => useActivity("arbitrum-one", "7d"));
    await waitFor(() => expect(result.current.data).toBe(series));
    expect(getActivity).toHaveBeenCalledWith("arbitrum-one", "7d", expect.objectContaining({ signal: expect.any(AbortSignal) }));
  });

  it("fetches nothing without a network", () => {
    const { result } = renderHook(() => useActivity(null, "7d"));
    expect(result.current.data).toBeNull();
    expect(getActivity).not.toHaveBeenCalled();
  });
});
