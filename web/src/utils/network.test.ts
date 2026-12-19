import { describe, expect, it } from "vitest";
import type { NetworkStatus, StatusResponse } from "@/types";
import { canonicalNetworkName, findNetwork, isChainIdParam, isUnknownNetwork, matchingNetworkStatus, networkLabel, networkPricerModel } from "./network";

const networks = [
  { name: "robinhood", chainId: 4663 },
  { name: "arbitrum-one", chainId: 42161 },
];

describe("network route helpers", () => {
  it("finds a network by name or by chain id", () => {
    expect(findNetwork(networks, "robinhood")?.chainId).toBe(4663);
    expect(findNetwork(networks, "4663")?.name).toBe("robinhood");
    expect(findNetwork(networks, "42161")?.name).toBe("arbitrum-one");
    expect(findNetwork(networks, "nope")).toBeUndefined();
  });
  it("takes the model from a live sample before network metadata", () => {
    expect(networkPricerModel({ model: "legacy" }, { model: "constraints" })).toBe("legacy");
    expect(networkPricerModel(null, { model: "constraints" })).toBe("constraints");
    expect(networkPricerModel(null, null)).toBe("unknown");
  });
  it("treats a chain-id route as known, and an unlisted name as unknown only once the list is loaded", () => {
    expect(isUnknownNetwork(networks, "4663")).toBe(false);
    expect(isUnknownNetwork(networks, "robinhood")).toBe(false);
    expect(isUnknownNetwork(networks, "nope")).toBe(true);
    expect(isUnknownNetwork(null, "nope")).toBe(false);
  });
  it("redirects a chain-id route to the canonical name once the server confirms it", () => {
    expect(canonicalNetworkName("4663", { name: "robinhood", chainId: 4663 })).toBe("robinhood");
    expect(canonicalNetworkName("robinhood", { name: "robinhood", chainId: 4663 })).toBeNull();
    expect(canonicalNetworkName("4663", null)).toBeNull();
    // A hello for another network never redirects.
    expect(canonicalNetworkName("4663", { name: "arbitrum-one", chainId: 42161 })).toBeNull();
  });
});

const statusEntry = (name: string, chainId: number, state: NetworkStatus["status"]): NetworkStatus => ({
  name,
  chainId,
  enabled: state !== "disabled",
  headBlock: 0,
  headAt: null,
  lagSeconds: null,
  lastSampleAt: null,
  lastError: null,
  rateLimitEvents: 0,
  last429At: null,
  backfillCursor: null,
  arbosVersion: null,
  degraded: false,
  capacity: { configuredCallsPerSecond: 0, requiredCallsPerSecond: 0, observedCallsPerSecond: 0, headroomCallsPerSecond: 0, saturated: false, at: null, checkpointError: false },
  holes: { pending: 0, blocks: 0, unfillable: 0, retrying: 0, oldestAgeSeconds: 0, checkpointError: false, pendingBlocks: 0, oldestPendingAt: null, oldestPendingAgeSeconds: null },
  status: state,
  degradedReasons: [],
  collector: null,
  activeEndpoint: 0,
  failovers: 0,
  endpoints: [],
});

describe("matchingNetworkStatus", () => {
  const status: StatusResponse = { version: "test", status: "healthy", networks: [statusEntry("robinhood", 4663, "healthy"), statusEntry("sepolia", 11155111, "disabled")] };

  it("matches by chain id, then by name", () => {
    expect(matchingNetworkStatus(status, { chainId: 4663 }, null)?.name).toBe("robinhood");
    expect(matchingNetworkStatus(status, null, { name: "robinhood", chainId: 1 })?.name).toBe("robinhood");
    expect(matchingNetworkStatus(null, { chainId: 4663 }, null)).toBeNull();
  });

  it("finds a disabled network by its route alone, which /networks and /live leave out", () => {
    expect(matchingNetworkStatus(status, null, null, "sepolia")?.status).toBe("disabled");
    expect(matchingNetworkStatus(status, null, null, "11155111")?.status).toBe("disabled");
    expect(matchingNetworkStatus(status, null, null, "nowhere")).toBeNull();
  });
});

describe("networkLabel", () => {
  it("title cases a slug, so a server rendered title reads as a name", () => {
    expect(networkLabel("robinhood")).toBe("Robinhood");
    expect(networkLabel("arbitrum-one")).toBe("Arbitrum One");
    expect(networkLabel("robinhood-testnet")).toBe("Robinhood Testnet");
    expect(networkLabel("arbitrum-sepolia")).toBe("Arbitrum Sepolia");
  });
  it("names a chain-id route after the id rather than guessing at a name", () => {
    expect(networkLabel("4663")).toBe("Chain 4663");
    expect(networkLabel("42161")).toBe("Chain 42161");
  });
  it("survives the shapes a route parameter can arrive in", () => {
    expect(networkLabel("")).toBe("");
    expect(networkLabel("-a--b-")).toBe("A B");
  });
  it("tells the two route forms apart", () => {
    expect(isChainIdParam("4663")).toBe(true);
    expect(isChainIdParam("robinhood")).toBe(false);
    expect(isChainIdParam("arbitrum-one")).toBe(false);
    expect(isChainIdParam("")).toBe(false);
  });
});
