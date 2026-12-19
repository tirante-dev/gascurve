"use client";

import { useParams, usePathname, useRouter } from "next/navigation";
import { useCallback, useEffect } from "react";
import { trackEvent } from "@/lib/analytics";
import { swapNetwork } from "@/lib/pages";

export const DEFAULT_NETWORK = "robinhood";
export const NETWORK_STORAGE_KEY = "gascurve:network";

const NAME_PATTERN = /^[a-z0-9-]{1,64}$/;

export function isValidNetworkName(value: unknown): value is string {
  return typeof value === "string" && NAME_PATTERN.test(value);
}

export function readStoredNetwork(): string | null {
  try {
    const value = window.localStorage.getItem(NETWORK_STORAGE_KEY);
    return isValidNetworkName(value) ? value : null;
  } catch {
    return null;
  }
}

export function storeNetwork(name: string): void {
  try {
    window.localStorage.setItem(NETWORK_STORAGE_KEY, name);
  } catch {
    // Private mode or blocked storage: the choice simply is not remembered.
  }
}

/**
 * The network from the route, persisted as the last choice. `setNetwork`
 * pushes a history entry; `replaceNetwork` swaps the current one, for
 * redirecting a chain-id route to its canonical name. Both keep the page and
 * its hash, so switching chains on the Fast Feed tab stays on the Fast Feed tab.
 */
export function useNetwork(): { network: string; setNetwork: (name: string) => void; replaceNetwork: (name: string) => void } {
  const params = useParams<{ network?: string | string[] }>();
  const router = useRouter();
  const pathname = usePathname() ?? "/";
  const raw = Array.isArray(params?.network) ? params.network[0] : params?.network;
  const network = isValidNetworkName(raw) ? raw : DEFAULT_NETWORK;

  useEffect(() => {
    storeNetwork(network);
  }, [network]);

  const setNetwork = useCallback(
    (name: string) => {
      if (!isValidNetworkName(name) || name === network) return;
      storeNetwork(name);
      trackEvent("network-switch", { from: network, to: name });
      router.push(`${swapNetwork(pathname, name)}${window.location.search}${window.location.hash}`);
    },
    [network, pathname, router],
  );

  const replaceNetwork = useCallback(
    (name: string) => {
      if (!isValidNetworkName(name) || name === network) return;
      storeNetwork(name);
      router.replace(`${swapNetwork(pathname, name)}${window.location.search}${window.location.hash}`);
    },
    [network, pathname, router],
  );

  return { network, setNetwork, replaceNetwork };
}
