// Route parameter helpers. The api accepts a network by name or by chain id
// (docs/ARCHITECTURE.md section 6), so the web app must treat `/4663` as
// Robinhood, not as an unknown network.

import type { LiveSnapshot, Network, NetworkStatus, PricerModel, StatusResponse } from "@/types";

export function findNetwork<T extends Pick<Network, "name" | "chainId">>(networks: readonly T[], param: string): T | undefined {
  return networks.find((n) => n.name === param || String(n.chainId) === param);
}

/** A live sample names the model that priced it; network metadata is only the fallback before a sample arrives. */
export function networkPricerModel(snapshot: Pick<LiveSnapshot, "model"> | null, network: Pick<Network, "model"> | null): PricerModel {
  return snapshot?.model ?? network?.model ?? "unknown";
}

/**
 * The /status entry for the network on screen: by the sample's or the metadata's chain id, then by name,
 * then by the route itself. The route is the only handle on a disabled network, which /networks and
 * /live leave out while /status still lists it.
 */
export function matchingNetworkStatus(status: StatusResponse | null, snapshot: Pick<LiveSnapshot, "chainId"> | null, info: Pick<Network, "name" | "chainId"> | null, route?: string): NetworkStatus | null {
  if (!status) return null;
  const chainId = snapshot?.chainId ?? info?.chainId;
  return (
    status.networks.find((candidate) => chainId !== undefined && candidate.chainId === chainId) ??
    status.networks.find((candidate) => info !== null && candidate.name === info.name) ??
    (route === undefined ? undefined : findNetwork(status.networks, route)) ??
    null
  );
}

/** True when the api's network list is loaded and does not contain `param` under either form. */
export function isUnknownNetwork(networks: readonly Pick<Network, "name" | "chainId">[] | null, param: string): boolean {
  return networks !== null && findNetwork(networks, param) === undefined;
}

/** The canonical route for `param` once the server has confirmed the network: `/4663` resolves to
 * `robinhood`. Null when the route already uses the name, or when `param` is not the confirmed chain id. */
export function canonicalNetworkName(param: string, confirmed: Pick<Network, "name" | "chainId"> | null): string | null {
  if (!confirmed || confirmed.name === param) return null;
  return String(confirmed.chainId) === param ? confirmed.name : null;
}

export function isChainIdParam(param: string): boolean {
  return /^\d+$/.test(param);
}

/** A readable name for a route parameter, for titles rendered on the server before the api has confirmed
 * the network. Slugs become title case; a chain id route is named after the id rather than guessed at. */
export function networkLabel(param: string): string {
  if (isChainIdParam(param)) return `Chain ${param}`;
  return param
    .split("-")
    .filter((part) => part !== "")
    .map((part) => part.charAt(0).toUpperCase() + part.slice(1))
    .join(" ");
}
