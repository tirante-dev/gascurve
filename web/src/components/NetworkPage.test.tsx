import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { Network, NetworkStatus, OwnerAction, Series, StatusResponse } from "@/types";

vi.mock("recharts", async (importOriginal) => {
  const original = await importOriginal<typeof import("recharts")>();
  return { ...original, ResponsiveContainer: ({ children }: { children: React.ReactNode }) => <div style={{ width: 400, height: 100 }}>{children}</div> };
});

const pushMock = vi.fn();
const replaceMock = vi.fn();
let routeParams: { network?: string } = { network: "4663" };
vi.mock("next/navigation", () => ({
  useParams: () => routeParams,
  useRouter: () => ({ push: pushMock, replace: replaceMock }),
}));

const networks: Network[] = [
  { name: "robinhood", displayName: "Robinhood Chain", chainId: 4663, explorerUrl: "https://explorer.example", model: "constraints", headBlock: 10, headAt: null, lagSeconds: null, enabled: true },
  { name: "arbitrum-one", displayName: "Arbitrum One", chainId: 42161, explorerUrl: "", model: "constraints", headBlock: 1, headAt: "2026-09-06T07:20:00Z", lagSeconds: 1, enabled: true },
];

const emptyApi = { data: null, error: null, loading: false, updatedAt: null, refresh: () => undefined };
const refreshMock = vi.fn();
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
let statusData: StatusResponse | null = null;
const apiOptions = new Map<string, { refetchMs?: number } | undefined>();
vi.mock("@/hooks/useApi", () => ({
  useApi: (key: string | null, _fetcher: unknown, options?: { refetchMs?: number }) => {
    if (key !== null) apiOptions.set(key, options);
    if (key === "networks") return { ...emptyApi, data: networks };
    if (key === "status") return { ...emptyApi, data: statusData, refresh: refreshMock };
    return { ...emptyApi, refresh: refreshMock };
  },
}));
let seriesData: Series | null = null;
const seriesRefreshMock = vi.fn();
const seriesRanges: (string | null)[] = [];
vi.mock("@/hooks/useSeries", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/hooks/useSeries")>()),
  useSeries: (_network: string | null, range: string | null) => {
    seriesRanges.push(range);
    return { ...emptyApi, data: seriesData, refresh: () => seriesRefreshMock(range) };
  },
}));

let liveInfo: Network | null = null;
let liveReorgs = 0;
let liveOwnerActions: OwnerAction[] = [];
vi.mock("@/hooks/useLive", () => ({
  useLive: () => ({ snapshot: null, recentBlocks: [], status: "connecting", networkInfo: liveInfo, ownerActions: liveOwnerActions, reorgs: liveReorgs, resyncing: false, error: null }),
}));

import { ModelSummary, NetworkPage, OWNER_ACTION_REFETCH_MS } from "./NetworkPage";
import { NetworkSwitcher } from "./NetworkSwitcher";

describe("NetworkPage with a chain-id route", () => {
  beforeEach(() => {
    replaceMock.mockReset();
    pushMock.mockReset();
    routeParams = { network: "4663" };
    liveInfo = null;
    seriesData = null;
    liveReorgs = 0;
    liveOwnerActions = [];
    refreshMock.mockReset();
    seriesRefreshMock.mockReset();
    seriesRanges.length = 0;
    apiOptions.clear();
    statusData = null;
  });

  it("says collection is disabled for a network only /status still lists, instead of calling it unknown", () => {
    routeParams = { network: "sepolia" };
    statusData = { version: "test", status: "healthy", networks: [statusEntry("sepolia", 11155111, "disabled")] };
    render(<NetworkPage network="sepolia" />);
    expect(screen.getByText(/so the api serves no live data or history for it/)).toHaveTextContent("Collection is disabled for sepolia, so the api serves no live data or history for it. Pick another network from the list above.");
    // Why now and the footer find it through /status too.
    expect(screen.getByText(/Collection is disabled for this network\./)).toBeInTheDocument();
    expect(screen.queryByText(/does not know a network called/)).toBeNull();
    expect(screen.getByText("Collection disabled")).toBeInTheDocument();
  });

  it("revalidates the owner-action list on an interval and again on every reorg", () => {
    routeParams = { network: "robinhood" };
    const { rerender } = render(<NetworkPage network="robinhood" />);
    // A live action received after the initial request is only kept in memory;
    // the persisted list is refreshed on its own so it cannot drift.
    expect(OWNER_ACTION_REFETCH_MS).toBe(300_000);
    expect(apiOptions.get("robinhood:owner-actions")).toEqual({ refetchMs: OWNER_ACTION_REFETCH_MS });
    expect(refreshMock).not.toHaveBeenCalled();
    // A reorg can orphan a persisted action, so the list is revalidated then too.
    liveReorgs = 1;
    rerender(<NetworkPage network="robinhood" />);
    expect(refreshMock).toHaveBeenCalledTimes(1);
    // And only once per reorg.
    rerender(<NetworkPage network="robinhood" />);
    expect(refreshMock).toHaveBeenCalledTimes(1);
    liveReorgs = 2;
    rerender(<NetworkPage network="robinhood" />);
    expect(refreshMock).toHaveBeenCalledTimes(2);
  });

  it("keeps Why now on a 24 h series of its own whatever the history shows, and refreshes both on an owner action", async () => {
    routeParams = { network: "robinhood" };
    const action = (block: number): OwnerAction => ({ block, at: "2026-09-06T07:20:00Z", txHash: `0x${block}`, method: "setMinimumL2BaseFee", selector: "0xcc0d556a", args: {} });
    const { rerender } = render(<NetworkPage network="robinhood" />);
    // A state of its own, so a range switch never hands Why now the history's empty slot. The request
    // itself is still shared while both ask for 24 h.
    expect(seriesRanges.slice(0, 2)).toEqual(["24h", "24h"]);
    liveOwnerActions = [action(1_300)];
    rerender(<NetworkPage network="robinhood" />);
    expect(seriesRefreshMock.mock.calls.filter(([range]) => range === "24h")).toHaveLength(2);
    seriesRefreshMock.mockReset();
    await userEvent.click(within(screen.getByRole("group", { name: "History range" })).getByRole("button", { name: "1h" }));
    seriesRanges.length = 0;
    rerender(<NetworkPage network="robinhood" />);
    expect(seriesRanges.slice(0, 2)).toEqual(["1h", "24h"]);
    liveOwnerActions = [action(1_301), ...liveOwnerActions];
    rerender(<NetworkPage network="robinhood" />);
    // The history's own 1 h range and the 24 h series behind Why now are both refetched.
    expect(seriesRefreshMock.mock.calls.filter(([range]) => range === "1h")).toHaveLength(1);
    expect(seriesRefreshMock.mock.calls.filter(([range]) => range === "24h")).toHaveLength(1);
  });

  it("says the parameters changed when a pricing call arrives, and refetches the range that call redefined", () => {
    routeParams = { network: "robinhood" };
    const action = (block: number, method: string): OwnerAction => ({ block, at: "2026-09-06T07:20:00Z", txHash: `0x${block}`, method, selector: "0xcc0d556a", args: {} });
    const { rerender } = render(<NetworkPage network="robinhood" />);
    expect(screen.queryByText(/Parameters changed at block/)).toBeNull();
    expect(seriesRefreshMock).not.toHaveBeenCalled();
    // A floor change is history the range must be refetched for, but it does not redefine the cards.
    // Every asker refetches, since each holds a range of its own.
    liveOwnerActions = [action(1_233, "setMinimumL2BaseFee")];
    rerender(<NetworkPage network="robinhood" />);
    expect(screen.queryByText(/Parameters changed at block/)).toBeNull();
    // The history section, the hero, and the 24 h series behind Why now.
    expect(seriesRefreshMock).toHaveBeenCalledTimes(3);
    liveOwnerActions = [action(1_234, "setGasPricingConstraints"), ...liveOwnerActions];
    rerender(<NetworkPage network="robinhood" />);
    const notice = screen.getByText(/Parameters changed at block/);
    expect(notice).toHaveTextContent("Parameters changed at block 1,234");
    expect(notice).toHaveTextContent("setGasPricingConstraints");
    expect(within(notice).getByRole("link", { name: "See the owner actions." })).toHaveAttribute("href", "#owner");
    // The 30d and all-time ranges never refetch on their own, so the socket is what refreshes them.
    expect(seriesRefreshMock).toHaveBeenCalledTimes(6);
    rerender(<NetworkPage network="robinhood" />);
    expect(seriesRefreshMock).toHaveBeenCalledTimes(6);
  });

  it("lets every heading stand alone, with no section description under it", () => {
    routeParams = { network: "robinhood" };
    render(<NetworkPage network="robinhood" />);
    for (const title of ["Live", "The pricer, live", "How the fee works", "History", "Fee flows", "L1", "Owner actions"]) {
      expect(screen.getByRole("heading", { name: title, level: 2 })).toBeInTheDocument();
    }
    expect(screen.getByRole("heading", { name: "Robinhood Chain gas pricing", level: 1 })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Skip to content" })).toHaveAttribute("href", "#main-content");
    expect(screen.getByRole("navigation", { name: "Dashboard sections" })).toContainElement(screen.getByRole("link", { name: "Why now" }));
    expect(screen.queryByText(/The base fee right now, the floor it sits on/)).toBeNull();
    expect(screen.queryByText(/One card per constraint/)).toBeNull();
    expect(screen.queryByText(/Base fee, the split of x across constraints/)).toBeNull();
    expect(screen.queryByText(/The floor in force at each block goes to the infra account/)).toBeNull();
    expect(screen.queryByText(/What the chain pays Ethereum/)).toBeNull();
    expect(screen.queryByText(/Parameter changes decoded from OwnerActs logs/)).toBeNull();
  });

  it("skips the header and continues through the compact section navigator by keyboard", async () => {
    routeParams = { network: "robinhood" };
    const user = userEvent.setup();
    render(<NetworkPage network="robinhood" />);
    const skip = screen.getByRole("link", { name: "Skip to content" });
    expect(skip).toHaveClass("motion-reduce:transition-none");
    await user.tab();
    expect(skip).toHaveFocus();
    await user.keyboard("{Enter}");
    expect(document.getElementById("main-content")).toHaveFocus();
    await user.tab();
    expect(screen.getByRole("link", { name: "Why now" })).toHaveFocus();
  });

  it("keeps a one-paragraph lead-in on the fee section and links to the network's explainer from it and from the header", () => {
    routeParams = { network: "robinhood" };
    render(<NetworkPage network="robinhood" />);
    // The prose itself moved to its own route; what stays is one paragraph and the link.
    expect(screen.queryByRole("heading", { name: "Two parts, one fee" })).toBeNull();
    expect(screen.getByText(/The explainer uses Robinhood Chain's current floor and constraint set/)).toBeInTheDocument();
    const links = screen.getAllByRole("link", { name: "How the fee works →" });
    expect(links).toHaveLength(2);
    for (const link of links) expect(link).toHaveAttribute("href", "/robinhood/how-it-works");
    // The live equation stayed behind, and the P4 chart went with the prose.
    expect(screen.getByText("minBaseFee")).toBeInTheDocument();
    expect(screen.queryByRole("figure", { name: /Degree-4 Taylor polynomial/ })).toBeNull();
  });

  it("treats /4663 as Robinhood and redirects to the canonical name after hello", () => {
    const { rerender } = render(<NetworkPage network="4663" />);
    expect(screen.queryByText(/does not know a network/)).toBeNull();
    expect(screen.getByText("Robinhood Chain · chain 4663")).toBeInTheDocument();
    // The line above the chain's name says what the page is in anyone's words.
    expect(screen.getByText("live gas prices")).toBeInTheDocument();
    expect(screen.getByRole("combobox", { name: "Network" })).toHaveValue("robinhood");
    expect(replaceMock).not.toHaveBeenCalled();
    liveInfo = networks[0];
    rerender(<NetworkPage network="4663" />);
    expect(replaceMock).toHaveBeenCalledWith("/robinhood");
    expect(pushMock).not.toHaveBeenCalled();
  });

  it("passes the network's pricer model to the history, so an empty set list is not read as legacy", () => {
    routeParams = { network: "robinhood" };
    seriesData = {
      range: "24h",
      resolution: "1m",
      from: 1,
      to: 61,
      constraintSets: [],
      ownerActions: [],
      points: [{ t: 1, blocks: 1, gasUsed: 1, gasPerSecond: 1, coverage: 1, completeness: "complete", feesWei: "0", baseFeeMin: "1", baseFeeAvg: "1", baseFeeMax: "1", exponentBips: 34, constraintBips: [34, 0], backlogs: [3_111_506, 0], backlogsMax: [3_111_506, 0], minBaseFee: "1", floorFeesWei: "0", surplusFeesWei: "0", constraintSetId: 0, replayErrorBips: 0 }],
    };
    // The model comes from the api's network list before any hello.
    const { rerender } = render(<NetworkPage network="robinhood" />);
    expect(screen.queryByText("legacy backlog")).toBeNull();
    expect(screen.getByText("C1 · definition unknown")).toBeInTheDocument();
    // A hello for a legacy network switches the labelling.
    liveInfo = { ...networks[0], model: "legacy" };
    rerender(<NetworkPage network="robinhood" />);
    expect(screen.getAllByText("legacy backlog").length).toBeGreaterThan(0);
    expect(replaceMock).not.toHaveBeenCalled();
  });

  it("still flags a name the api does not know", () => {
    routeParams = { network: "mystery" };
    render(<NetworkPage network="mystery" />);
    expect(screen.getByText(/does not know a network/)).toBeInTheDocument();
    expect(replaceMock).not.toHaveBeenCalled();
  });
});

describe("ModelSummary", () => {
  it("describes only the constraint model on constraint networks", () => {
    render(<ModelSummary model="constraints" snapshot={{ model: "constraints" }} network="robinhood" displayName="Robinhood Chain" />);
    expect(screen.getByText(/x is the sum over the chain's constraints/)).toHaveTextContent("Robinhood Chain's current floor and constraint set");
    expect(screen.queryByText(/legacy pricer keeps one compute-gas backlog/)).toBeNull();
    expect(screen.getByRole("link", { name: "How the fee works →" })).toHaveAttribute("href", "/robinhood/how-it-works");
  });

  it("uses live speed limit, tolerance, inertia, and backlog on legacy networks", () => {
    render(
      <ModelSummary
        model="legacy"
        snapshot={{ model: "legacy", legacy: { speedLimit: 7_000_000, inertia: 102, tolerance: 10, backlog: 90_000_000 } }}
        network="robinhood-testnet"
        displayName="Robinhood Testnet"
      />,
    );
    const summary = screen.getByText(/The legacy pricer keeps one compute-gas backlog/);
    expect(summary).toHaveTextContent("speed limit is 7 Mgas/s");
    expect(summary).toHaveTextContent("tolerance is 10");
    expect(summary).toHaveTextContent("inertia is 102");
    expect(summary).toHaveTextContent("legacy backlog is 90 Mgas");
    expect(summary).not.toHaveTextContent("sum over the chain's constraints");
  });

  it("says when a legacy sample has no current parameters", () => {
    render(<ModelSummary model="legacy" snapshot={{ model: "legacy" }} network="robinhood-testnet" displayName="Robinhood Testnet" />);
    expect(screen.getByText(/The legacy pricer keeps one compute-gas backlog/)).toHaveTextContent("current speed limit, tolerance, inertia, and legacy backlog are unavailable");
  });
});

describe("NetworkSwitcher with a chain-id route", () => {
  it("selects the matching network instead of adding a placeholder", () => {
    render(<NetworkSwitcher networks={networks} current="42161" onChange={vi.fn()} loading={false} />);
    const select = screen.getByRole("combobox", { name: "Network" });
    expect(within(select).getAllByRole("option")).toHaveLength(2);
    expect(select).toHaveValue("arbitrum-one");
  });
});
