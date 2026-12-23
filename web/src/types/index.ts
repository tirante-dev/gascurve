// Shapes mirror docs/ARCHITECTURE.md section 6 (REST) and section 7 (WebSocket).
// Field names are the contract with the Go api: do not rename them here.

export type PricerModel = "constraints" | "legacy" | "unknown";

export type NamedRange = "1h" | "24h" | "7d" | "30d" | "90d" | "all";

/** A span selected on a chart, in unix seconds. See lib/timeWindow. */
export type TimeWindow = `${number}..${number}`;

/** What a history view can be asked for. The api answers a TimeWindow as the range "custom". */
export type SeriesRange = NamedRange | TimeWindow;

export type AnsweredRange = NamedRange | "custom";

export type SeriesResolution = "block" | "1s" | "5s" | "1m" | "15m" | "1h";

/** Whether a series bucket's aggregates include every block in its span. */
export type SeriesCompleteness = "complete" | "partial" | "unknown";

export type ConstraintSetSource = "genesis" | "owner_action" | "observed";

export type Network = {
  name: string;
  displayName: string;
  chainId: number;
  explorerUrl: string;
  model: PricerModel;
  headBlock: number;
  /** Null until the collector has produced a head. */
  headAt: string | null;
  lagSeconds: number | null;
  enabled: boolean;
};

export type Constraint = {
  target: number;
  window: number;
  backlog: number;
  exponentBips: number;
};

export type ConstraintSetEntry = {
  target: number;
  window: number;
  startingBacklog: number;
};

export type ConstraintSet = {
  id: number;
  effectiveBlock: number;
  effectiveAt: string;
  source: ConstraintSetSource;
  constraints: ConstraintSetEntry[];
};

export type Account = { address: string; balance: string };

/** ETH/USD spot fetched by the collector's slow loop, server side; `at` is when it was fetched. */
export type EthUsd = { price: string; at: string; source: string };

export type LegacyParams = {
  speedLimit: number;
  inertia: number;
  tolerance: number;
  backlog: number;
};

export type Prices = {
  perL2Tx: string;
  perL1CalldataByte: string;
  perL2Storage: string;
  perArbGasBase: string;
  perArbGasCongestion: string;
  perArbGasTotal: string;
};

export type L1State = {
  baseFeeEstimate: string;
  surplus: string;
  feesAvailable: string;
  unitsSinceUpdate: number;
  lastUpdateAt: string;
  equilibrationUnits: number;
  perBatchGasCharge: number;
  rewardRate: number;
};

export type LiveSnapshot = {
  chainId: number;
  sampledAt: string;
  block: { number: number; ts: number; gasUsed: number; /** Null until receipt poster gas is available. Absent only during a rolling api upgrade. */ posterGas?: number | null; baseFee: string; txCount: number };
  baseFee: string;
  minBaseFee: string;
  multiplierBips: number;
  exponentBips: number;
  /** `unknown` when the sample has neither legacy parameters nor a constraint set. */
  model: PricerModel;
  constraints: Constraint[];
  legacy?: LegacyParams;
  prices: Prices;
  /** Total gas rates retained for API compatibility. */
  gasPerSecond: { s10: number; s60: number };
  /** Receipt-backed Nitro pricer input rates. Absent only during a rolling API upgrade. */
  computeGasPerSecond?: { s10: number | null; s60: number | null };
  l1?: L1State;
  accounts?: { infra: Account; network: Account; l1Reward: Account };
  replayErrorBips: number;
  /** ArbOS version producing blocks now, and what it says the replay is worth. Absent only during a rolling api upgrade. */
  arbosVersion?: number | null;
  replayFidelity?: ReplayFidelity;
  /** Null when the collector has no price. A price older than ten minutes is stale and the UI falls back to ETH. */
  ethUsd: EthUsd | null;
  /** Null before the first tick that aggregated receipts. Absent only during a rolling api upgrade. */
  activity?: Activity | null;
  /** Null on a chain without Fast Feed and until its round has been read. Absent only during a rolling api upgrade. */
  fastFeed?: FastFeed | null;
};

/** The 60 s up to the head block, and the last hour of minute buckets. Either is null while a block behind it has no aggregated receipts. */
export type Activity = {
  /** Whether the chain charges priority fees now; null until the collector has read it. */
  collectTips: boolean | null;
  minute: ActivityWindow | null;
  hour: ActivityWindow | null;
  /** When the data behind `hour` starts, later than an hour ago on a collector that has just started. */
  hourSince: string | null;
  /** The hour's leaders by tips. */
  topContracts: ContractActivity[];
};

export type ActivityWindow = {
  txs: number;
  failed: number;
  tipped: number;
  tippedFailed: number;
  creates: number;
  /** Distinct wallets, estimated above 256. */
  senders: number;
  tippers: number;
  /** Everything paid, tips included. */
  feesWei: string;
  tipsWei: string;
  failedTipsWei: string;
  swapTipsWei: string;
  /** Over tipping transactions, wei per gas; null when none tipped. */
  tipPrice: { p25: string; p50: string; p75: string; p90: string; p99: string; max: string } | null;
  medianTipWei: string | null;
  medianFeeWei: string | null;
};

/** `address` is null for the contract creations taken together. */
export type ContractActivity = { address: string | null; txs: number; tipped: number; gasUsed: number; tipsWei: string };

/** The sequencer feed's ticket sale. Amounts are in the smallest unit of `token`. */
export type FastFeed = {
  contract: string;
  token: string;
  decimals: number;
  round: number;
  roundEndAt: string;
  roundSeconds: number;
  price: string;
  roundSold: number;
  roundTarget: number;
  roundMax: number;
  /** When the round opens to everyone. The fields from here to `recent` are absent only during a rolling api upgrade. */
  holdersEndAt?: string;
  /** What the next round charges if nothing more sells, and if this one sells out. Null while the owner has a change queued. */
  nextPrice?: string | null;
  nextPriceMax?: string | null;
  updateQueued?: boolean;
  /** The tickets giving access now, sold in the round before. Null until the purchase history has been read. */
  active?: { tickets: number; buyers: number } | null;
  recent?: TicketSale[];
  /** Null until the purchase history has been read up to the head. */
  totals: { tickets: number; buyers: number; revenue: string; dayRevenue: string } | null;
};

/** One purchase. `wanted` is what the buyer asked for, null until its log has been read again. */
export type TicketSale = { at: string; txHash: string; logIndex: number; buyer: string; round: number; price: string; tickets: number; wanted: number | null };

/** `rounds` consecutive rounds from `round`, which began at `t`. Counts are sums over them; prices are null when none sold. */
export type RoundPoint = { round: number; rounds: number; t: number; tickets: number; buyers: number; renewed: number; priceMin: string | null; priceMax: string | null; revenue: string };

export type TicketBuyer = { address: string; tickets: number; rounds: number; spent: string; lastRound: number };

/** One ticket in each of the last `rounds` finished rounds, `priced` of which had a sale and so a known price. */
export type SeatCost = { seconds: number; rounds: number; priced: number; cost: string };

/** Whole rounds, `firstRound` through `lastRound`. `extended` when the range alone held too few to chart. */
export type FastFeedHistory = {
  token: string;
  decimals: number;
  firstRound: number;
  lastRound: number;
  roundSeconds: number;
  extended: boolean;
  points: RoundPoint[];
  total: { rounds: number; tickets: number; revenue: string; renewed: number; buyers: number; newBuyers: number; wanted: number | null; keys: number | null };
  topBuyers: TicketBuyer[];
  seatCosts: SeatCost[];
  recent: TicketSale[];
};

/** `fastFeed` is null on a chain without a ticket contract, or before its sales have been read. */
export type FastFeedSeries = { range: AnsweredRange; fastFeed: FastFeedHistory | null };

/** The same ranges as the series: one range control drives every page. */
export type ActivityRange = SeriesRange;

/** One step of activity history. `activity` is null when a block in the step has no aggregated receipts. */
export type ActivityPoint = { t: number; blocks: number; activity: ActivityWindow | null };

/** Fast Feed sales of one step, in the smallest unit of the token. Steps with no sale are left out. */
export type TicketPoint = { t: number; tickets: number; buyers: number; revenue: string; priceMin: string; priceMax: string };

export type TicketSeries = { token: string; decimals: number; points: TicketPoint[] };

/**
 * The activity history of a range. `total` and `topContracts` cover the known steps only, `knownBlocks`
 * of `blocks`, so a range with gaps reads as partial rather than low.
 */
export type ActivitySeries = {
  range: AnsweredRange;
  resolution: string;
  /** Seconds per point. */
  step: number;
  start: number;
  end: number;
  points: ActivityPoint[];
  total: ActivityWindow | null;
  blocks: number;
  knownBlocks: number;
  topContracts: ContractActivity[];
  /** Null on a chain without a ticket contract, or before the collector has described it. */
  fastFeed: TicketSeries | null;
};

export type BlockActivity = { txs: number; failed: number; tipped: number; tipsWei: string; /** Highest tip, wei per gas. */ tipMax: string };

export type BlockPoint = {
  number: number;
  ts: number;
  gasUsed: number;
  /** Receipt-backed L1 poster gas. Absent only during a rolling api upgrade. */
  posterGas?: number | null;
  baseFee: string;
  /**
   * The model's fee for this block, computed while replaying its parent. Null when the parent was not
   * replayed: a cold start, a reorg, or the block after a gap.
   */
  predictedBaseFee: string | null;
  /** End-of-block backlogs (after AddGas). */
  backlogs: number[];
  /**
   * Per-constraint exponents that priced this block; sums to exponentBips. Null with no prediction,
   * and for pricing version 0 rows, history recorded before the breakdown existed.
   */
  constraintBips: number[] | null;
  exponentBips: number;
  /** Floor in force at this block; null for pricing version 0 (history without the breakdown). */
  minBaseFee: string | null;
  anchored: boolean;
  /** ArbOS version that produced the block, from its header. Null for history stored before it was recorded. */
  arbosVersion?: number | null;
  /** Null when the block's receipts were not aggregated. Absent only during a rolling api upgrade. */
  activity?: BlockActivity | null;
};

export type SeriesPoint = {
  t: number;
  blocks: number;
  gasUsed: number;
  /** Sum of receipt gasUsedForL1. Null or absent until historical receipt recomputation. */
  posterGas?: number | null;
  /** Total gas rate retained for API compatibility. */
  gasPerSecond: number;
  /** Nitro pricer input rate. Null until receipt poster gas is available; absent only during a rolling api upgrade. */
  computeGasPerSecond?: number | null;
  /**
   * The lowest and highest compute rate any unit of `Series.spreadSeconds` inside the bucket
   * carried: the band around the average. Null together for a bucket holding a unit whose poster
   * gas is unknown, and absent only during a rolling api upgrade.
   */
  computeGasPerSecondMin?: number | null;
  computeGasPerSecondMax?: number | null;
  /**
   * The share of the bucket the collector indexed when it can be measured.
   * Bounded missing intervals reduce it. Insufficient time bounds make it null.
   * Both gas rates cover the measured span, so rates and averages read normally.
   */
  coverage: number | null;
  /** Complete when all blocks are present, partial when an omission is known, and unknown when the available time bounds cannot locate a missing range. */
  completeness: SeriesCompleteness;
  feesWei: string;
  baseFeeMin: string;
  baseFeeAvg: string;
  baseFeeMax: string;
  exponentBips: number;
  /** Start-of-block values of the bucket's last block; null for pricing version 0 history. */
  constraintBips: number[] | null;
  backlogs: number[];
  backlogsMax: number[];
  /** Floor in force at the bucket's last block; null when any block in the bucket has pricing version 0. */
  minBaseFee: string | null;
  /** Compute gas times min(baseFee, minBaseFee), paid to infrastructure. */
  floorFeesWei: string | null;
  /** Compute congestion fees paid to the network account. */
  surplusFeesWei: string | null;
  /** Poster gas times baseFee, paid to the L1 pricer funds pool. Absent only during a rolling api upgrade. */
  posterFeesWei?: string | null;
  constraintSetId: number;
  replayErrorBips: number;
  /**
   * The ArbOS versions of the blocks in the bucket, null together when any of them did not record
   * one. They differ exactly when the bucket spans an upgrade. Absent only during a rolling api
   * upgrade.
   */
  arbosVersionMin?: number | null;
  arbosVersionMax?: number | null;
  /** What those versions say the replay behind the bucket is worth. Absent only during a rolling api upgrade. */
  replayFidelity?: ReplayFidelity;
};

/**
 * `verified`: the measurement covers the bucket, whether it ran one ArbOS version or spanned an upgrade
 * someone replayed through. `boundary`: it spans an upgrade nobody has replayed through, so the replay
 * carried backlogs from one pricing model into the next unchecked. `unverified`: one known version
 * nobody has measured. `unknown`: a block recorded no version.
 */
export type ReplayFidelity = "verified" | "boundary" | "unverified" | "unknown";

export type OwnerAction = {
  block: number;
  at: string;
  txHash: string;
  method: string;
  selector: string;
  args: Record<string, unknown>;
};

export type Series = {
  range: AnsweredRange;
  resolution: SeriesResolution;
  /**
   * The window the range asked for, in unix seconds: the axis's own extent,
   * not the extent of the buckets. For `all`, `from` is the first indexed
   * point's time, and equals `to` when nothing is indexed at all.
   */
  from: number;
  to: number;
  /**
   * The width of the unit the points' load band is measured over: a second inside a 5s or 1m
   * bucket, a minute inside 15m, a quarter hour inside 1h. Null for the per-block resolution,
   * whose points have no interior, and absent only during a rolling api upgrade.
   */
  spreadSeconds?: number | null;
  constraintSets: ConstraintSet[];
  ownerActions: OwnerAction[];
  points: SeriesPoint[];
};

export type ConstraintsResponse = { current: ConstraintSet | null; history: ConstraintSet[] };

export type BatchPoint = {
  t: number;
  batches: number;
  gasSpent: number;
  weiSpent: string;
  l1BaseFeeAvg: string;
  calldataBytes: number;
};

export type BatchResolution = "batch" | "1m" | "15m" | "1h";

/** `from` and `to` are the requested window, as on Series. */
export type BatchSeries = { range: string; resolution: BatchResolution; from: number; to: number; points: BatchPoint[] };

export type L1Point = {
  t: number;
  baseFeeEstimate: string;
  surplus: string;
  feesAvailable: string;
  unitsSinceUpdate: number;
};

/** `from` and `to` are the requested window, as on Series. */
export type L1Series = { range: string; from: number; to: number; points: L1Point[] };

export type HealthStatus = "healthy" | "degraded" | "disabled";

export type RPCCapacity = {
  configuredCallsPerSecond: number;
  requiredCallsPerSecond: number;
  observedCallsPerSecond: number;
  headroomCallsPerSecond: number | null;
  saturated: boolean;
  at: string | null;
  checkpointError: boolean;
};

export type MissingRangesStatus = {
  pending: number;
  blocks: number;
  unfillable: number;
  retrying: number;
  oldestAgeSeconds: number;
  checkpointError: boolean;
  pendingBlocks: number;
  oldestPendingAt: string | null;
  oldestPendingAgeSeconds: number | null;
};

export type CollectorLoopStatus = {
  lastSuccessAt: string | null;
  lastErrorAt: string | null;
  lastError: string | null;
  lastDurationMs: number;
  staleAfterSeconds: number;
};

export type CollectorTelemetry = {
  heartbeatAt: string | null;
  heartbeatAgeSeconds?: number;
  heartbeatStaleAfterSeconds: number;
  observedHead: number;
  indexedHead: number;
  headLagBlocks: number;
  loops: { fast: CollectorLoopStatus; slow: CollectorLoopStatus; history: CollectorLoopStatus };
  rpc: { calls: number; requests: number; errors: number; callsLast10Seconds: number; rateLimitEvents: number; last429At: string | null; averageLatencyMs: number };
  database: { operations: number; errors: number; averageLatencyMs: number; lastLatencyMs: number };
};

export type EndpointStatus = {
  index: number;
  ws: boolean;
  archive: boolean;
  disabled: boolean;
  error: string | null;
  wsCooling: boolean;
  wsError: string | null;
};

export type ListenerStatus = { ready: boolean; reconnects: number; lastError: string | null };

export type NetworkStatus = {
  name: string;
  chainId: number;
  enabled: boolean;
  headBlock: number;
  headAt: string | null;
  lagSeconds: number | null;
  lastSampleAt: string | null;
  lastError: string | null;
  rateLimitEvents: number;
  last429At: string | null;
  backfillCursor: string | null;
  arbosVersion: string | null;
  degraded: boolean;
  capacity: RPCCapacity;
  holes: MissingRangesStatus;
  status: HealthStatus;
  degradedReasons: string[];
  collector: CollectorTelemetry | null;
  activeEndpoint: number;
  failovers: number;
  endpoints: EndpointStatus[];
};

export type StatusResponse = {
  version: string;
  status: Exclude<HealthStatus, "disabled">;
  listener?: ListenerStatus;
  networks: NetworkStatus[];
};

export type ApiErrorBody = { error: { code: string; message: string } };

// WebSocket messages (section 7).

export type HelloData = { network: Network; snapshot: LiveSnapshot | null; recentBlocks: BlockPoint[] };

/** Sent before the next tick: drop every block above `ancestor`, append `blocks` (canonical, oldest first). */
export type ReorgData = { chainId: number; ancestor: number; blocks: BlockPoint[] };

export type ServerMessage =
  | { type: "hello"; data: HelloData }
  | { type: "reorg"; data: ReorgData }
  | { type: "tick"; data: LiveSnapshot }
  | { type: "blocks"; data: BlockPoint[] }
  | { type: "owner_action"; data: OwnerAction }
  | { type: "error"; error: { code: string; message: string } }
  | { type: "ping" };

export type ClientMessage = { type: "pong" } | { type: "subscribe"; network: string };

export type LiveStatus = "connecting" | "open" | "reconnecting" | "polling";
