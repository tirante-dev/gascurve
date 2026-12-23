"use client";

import { useState } from "react";
import type { ApiState } from "./useApi";

/**
 * A network's data, keeping the last that loaded on screen while another range loads or fails, so the
 * page does not collapse under the reader. Only a network that has never answered reads as null.
 */
export function useKept<T>(network: string | null, state: ApiState<T>): { series: T | null; loading: boolean; error: string | null } {
  const [kept, setKept] = useState<{ network: string | null; series: T } | null>(null);
  if (state.data !== null && (kept?.series !== state.data || kept.network !== network)) setKept({ network, series: state.data });
  return { series: state.data ?? (kept?.network === network ? kept.series : null), loading: state.loading, error: state.error };
}
