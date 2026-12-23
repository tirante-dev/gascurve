# Robinhood Chain Gas Explorer — Spec

One-page, auto-updating site that explains Robinhood Chain's multi-constraint gas pricer and shows it working: live per-block numbers plus 1h / 24h / 7d / 30d / 90d / all indexed history, sourced from the public RPC.

Everything in the "Verified facts" sections below was measured live against `https://rpc.mainnet.chain.robinhood.com` on 2026-09-06. Re-verify before shipping; the chain owner changes parameters regularly.

---

## 1. Goals

- Explain the mechanics: why fees can sit at the floor for weeks and then ratchet up for 11 days straight, what a tip buys, where the fees go.
- Show the mechanics: live decomposition of the base fee into its per-constraint contributions, backlogs draining and filling in real time, and the same series over 1h / 24h / 7d / 30d / 90d / all indexed history.
- Real-time first: the page updates every block-ish (~1 s) without a reload, driven by the viewer's browser polling the public RPC directly.
- Zero-cost infra: public RPC only, static hosting, one tiny collector for history.
- Be honest about what is measured vs. reconstructed (see §7).

Non-goals: wallet integration, per-transaction fee estimation UI, anything needing a paid RPC.

---

## 2. Verified facts about the chain

| Item | Value | How verified |
|---|---|---|
| Chain ID | 4663 (`0x1237`) | `eth_chainId` |
| Stack | Arbitrum Nitro `v3.11.4-rc.3`, ArbOS **61** (`ArbSys.arbOSVersion()` = 116 = 55 + 61) | `web3_clientVersion`, precompile |
| Gas token | ETH | docs |
| Block cadence | ~10.5 blocks/s (~0.9 M blocks/day), many blocks share a timestamp (second granularity) | block numbers vs. launch date |
| Head block | ~55.8 M | `eth_blockNumber` |
| Min base fee | **0.02 gwei** (set at block 174,150; genesis default was 0.1 gwei) | `getMinimumGasPrice`, OwnerActs |
| Block gas limit / max tx gas | 32 M / 32 M | `getMaxBlockGasLimit`, `getMaxTxGasLimit` |
| Pricing model in use | **Single-gas multi-constraint** (`getGasPricingConstraints` non-empty; `getMultiGasPricingConstraints` empty) | precompile |
| Live constraints | `[60 M gas/s, 15 s]` and `[40 M gas/s, 86 400 s]` | `getGasPricingConstraints` |
| Legacy params (dormant) | speed limit 7 M, inertia 102, tolerance 10, `getGasBacklog()` = 0 | precompile |
| Tips | `getCollectTips()` = true since block 140,470,121 (2026-12-17 17:08:04 UTC), false before it; `eth_maxPriorityFeePerGas` = 0 either way; see 3.1.1 | precompile, OwnerActs |
| Fast Feed | ticket contract `0x4f3de96f…1655`, sold in WETH, one-hour rounds, target 25 and at most 200 tickets a round; see 3.1.2 | contract calls, `TicketsPurchased` logs |
| L1 price per unit | ~0.0024 gwei (`getL1BaseFeeEstimate` = 2,369,608 wei); receipt `gasUsedForL1` remains the authoritative poster-gas charge | precompile, receipt |
| Fee accounts | infra (floor part): `0x5a2B80a9…9BE7` (402 ETH); network (congestion part): `0xbC5C3a7A…F067` (10,706 ETH); L1 reward: `0x8F516B99…82ea`; batch posters: sequencer alias + `0xDaa52608…87F4` | `ArbOwnerPublic`, `ArbAggregator`, `eth_getBalance` |
| Chain owner | `0x2A153c6A…5C09` (single owner) | `getAllChainOwners` |

### 2.1 Verified facts about the public RPC

| Capability | Result |
|---|---|
| Transport | HTTPS JSON-RPC only. **No WebSocket** on any tested host/path, so no `eth_subscribe`. Real-time = polling. |
| CORS | `access-control-allow-origin: *`, preflight cached 600 s → browsers can call it directly. |
| User agent | Cloudflare WAF returns **403** for Python's default UA. Browsers and curl are fine. Collector must send a real UA. |
| Batch requests | Supported. 100 items OK; 250 items → 429. |
| Rate limit | Counts **JSON-RPC calls, not HTTP requests**, per client IP. Two apparent limits: a burst cap (15 parallel batches × 20 = 300 calls in <1 s → 14 of 15 rejected; a single 250-item batch rejected) and a rolling quota of roughly **4,000 calls/min** (100-item header batches every 1.5 s ran fine for ~40 batches, then every batch was rejected). Sustained ~4 calls/s for minutes: never limited. Full-transaction block fetches (`eth_getBlockByNumber(n, true)`) appear to be weighted heavier: a 100-item full-tx batch was rejected outright while 20-item ones passed. Recovery is seconds. No `Retry-After` header. |
| `eth_getBlockReceipts` | Supported by the configured public RPCs. Each receipt includes `gasUsedForL1`; block 1,000,000 has 767 poster gas across two receipts. |
| `eth_feeHistory` | Max **1024** blocks/call (larger counts are silently clamped). `baseFeePerGas` matches headers exactly. **`gasUsedRatio` is not usable** (values like 1.0 for a 402 k-gas block; denominator is not 32 M). No timestamps. |
| Archive state | `eth_call` at historical blocks works only for roughly the last **~1,000–20,000 blocks** (a few minutes); older → `metadata is not found`. So precompile state (backlogs, L1 pricer, balances) **cannot be back-filled**. |
| `eth_getLogs` | Full-range (block 0 → latest) query on a sparse address returned in 2.4 s. Owner-action history is fully recoverable. |
| Sequencer feed | `wss://feed.mainnet.chain.robinhood.com` opens from a browser but streams ~3.6 MB/s of raw L2 messages with no base fee. Rejected as a data source. |

Budget derived from this: **≤ 5 calls/s sustained per IP, ≤ 100 calls per HTTP batch, never fire batches concurrently, exponential back-off on 429 starting at 2 s.**

---

## 3. The mechanics the page must explain

### 3.1 Three-destination fee

`fee = gasUsed × baseFee` remains the total a user pays. Nitro records poster gas as receipt `gasUsedForL1` and computes `computeGas = gasUsed - posterGas`. Infrastructure receives `computeGas × min(baseFee, minBaseFee)`, the network account receives `computeGas × (baseFee - min(baseFee, minBaseFee))`, and the L1 pricer funds pool receives `posterGas × baseFee`. The three destinations sum exactly to the total.

Source of truth: Nitro `arbos/tx_processor.go`, where `FillReceiptInfo` records `posterGas` as `GasUsedForL1` and `EndTxHook` performs the three transfers. Robinhood block 1,000,000 is a nonzero vector: `gasUsed=422716`, `posterGas=767`, `baseFee=20036000`, and `minBaseFee=20000000`. It yields `computeGas=421949`, total `8469537776000` wei, infrastructure `8438980000000` wei, network `15190164000` wei, and L1 poster `15367612000` wei.

#### 3.1.1 Priority fees (the priority gas auction)

A chain owner turns tips on with `ArbOwner.setCollectTips(true)` (selector `0xa858dbe2`). From then on a transaction also pays `computeGas × (effectiveGasPrice - baseFee)`, all of it to the network account. The tip is charged on compute gas only and does not feed the pricer. A legacy transaction pays its whole `gasPrice`, so anything above the base fee is a tip there too. While tips are off, the receipt's `effectiveGasPrice` equals the base fee.

| Chain | Tips on since | Block |
|---|---|---|
| Robinhood Chain | 2026-12-17 17:08:04 UTC | 140,470,121 |
| Robinhood Testnet | 2026-12-14 | 165,209,439 |
| Arbitrum One | 2026-09-23 17:20:03 UTC | 508,190,474 |
| Arbitrum Sepolia | 2026-09-18 | 310,279,549 |

The sequencer gathers transactions for a fraction of a second and orders each such round by tip; a block can hold more than one round. Robinhood blocks with more than one transaction were tip-sorted in all 28 sampled; Arbitrum One blocks were not, because one block spans several rounds. The waiting transactions are private, so a losing bid is never visible: every figure describes transactions that landed.

#### 3.1.2 Fast Feed tickets

Fast Feed is early access to the sequencer's transaction stream, sold as tickets by a contract (`OffchainLabs/feed-ticket-contracts`). A ticket bought in round N gives one connection during round N+1. For the first part of a round (`grandfatherPeriodEnd()`, half of it on every deployment) only holders from the round before can buy, up to the number they held.

The price follows EIP-4844: `minimumPrice * e^(excess / priceUpdateFraction)`, with `excess = max(0, excess + sold - target)` at each round's end. Replayed over 160 consecutive Robinhood Chain rounds (2026-12-16 to 2026-12-23), it reproduced every price charged. An order larger than what the round has left is filled in part, and `TicketsPurchased` records both what was wanted and what was sold; an order refused outright leaves no event. Changes by the owner are queued and apply from the next round (`isAdminUpdateQueued()`).

### 3.2 Multi-constraint pricer (the core on constraint-model networks)

Source of truth: `arbos/l2pricing/model.go`, `updatePricingModelSingleConstraints`.

Each constraint `i` has a target `T_i` (gas/s), an adjustment window `W_i` (s), and a backlog `B_i` (gas). Once per block, with `dt` = seconds since the previous block (0 for most blocks):

```
for each constraint i:
    B_i = max(0, B_i - T_i * dt)               # pay off backlog at the target rate
    x_i = B_i / (T_i * W_i)                    # exponent contribution (bips internally)
x = Σ x_i
baseFee = minBaseFee * P4(x)                   # if x > 0, else minBaseFee
after each tx: B_i += gasUsed - gasUsedForL1   # every constraint absorbs compute gas
```

`P4` is `ApproxExpBasisPoints(x, 4)`, which is **not** `e^x`: it is the degree-4 Taylor polynomial `1 + x + x²/2 + x³/6 + x⁴/24`. Live check on 2026-09-06: backlogs gave `x = 3.24`; `P4(3.24) = 19.8`; observed base fee was 19.99× the floor (0.3997 gwei). True `e^3.24` would be 25.6×. Above `x ≈ 2` the fee grows like `x⁴/24`, i.e. polynomially. The page should say this plainly and plot both curves.

Consequences to illustrate:

- **The 15 s constraint (60 M gas/s)** is the spike engine. A 900 M-gas burst (15 s at 60 M/s) adds `x = 1` on its own. It drains at 60 M/s, so it is usually zero within seconds of demand dropping.
- **The 86 400 s constraint (40 M gas/s)** is the ratchet. `T·W = 3.456 T gas`; each extra 1 T gas of backlog adds `x ≈ 0.29`. If average demand exceeds 40 M gas/s the backlog grows *all day*, and it takes a full day below target to shed one day's excess. This is why the base fee climbed for 11 straight days from Aug 24: sustained demand (~37–40 M gas/s) was above the then-target (18 M, then 30 M, then 40 M).
- **`getGasBacklog()` is misleading**: it returns the legacy backlog (0). The real backlogs are the third element of each `getGasPricingConstraints()` triple.
- **Owner resets**: every `setGasPricingConstraints` call replaces the backlogs with the `startingBacklog` values supplied (0 on Aug 20, 7.49 T on Sep 1, 9.99 T on Sep 3). The fee can therefore jump discontinuously at an owner action.
- Multi-gas (per-resource: compute, storage, history…) constraints exist in the precompile (`getMultiGasBaseFee` returns 9 identical values today) but are not configured. Mention as "not active".

On a network whose live model is `legacy`, the page must not reuse this constraint explanation. The legacy pricer keeps one compute-gas backlog. Each elapsed second subtracts `speedLimit`, stopping at zero. `tolerance × speedLimit` is the backlog threshold below which the exponent is zero. Above it, `(backlog - tolerance × speedLimit) / (inertia × speedLimit)` supplies the exponent for the same `P4` fee multiplier. The explainer and live summary show the sampled speed limit, inertia, tolerance, and legacy backlog when available. If the model or its parameters are unavailable, the page says so and does not infer constraint or legacy values.

### 3.3 Constraint-change history (recovered from `OwnerActs` logs on ArbOwner `0x…70`)

| Block | UTC | Constraints `[gas/s, window s, starting backlog]` |
|---|---|---|
| 28 (genesis config) | 2026-04-30 20:37 | 6 constraints: [60M,9], [41M,52], [29M,329], [20M,2105], [14M,13485], [10M,86400], all backlog 0 |
| 174,150 | 2026-06-24 20:28 | (min base fee 0.1 → 0.02 gwei) |
| 6,322,119 | 2026-07-10 19:12 | [60M,15,0], [15M,86400,1.106T] |
| 18,424,412 | 2026-07-24 20:08 | [60M,15,0], [20M,86400,2.970T] |
| 41,739,400 | 2026-08-20 21:21 | [60M,15,0], [18M,86400,0] |
| 51,865,079 | 2026-09-01 16:33 | [60M,15,0], [30M,86400,7.492T] |
| 53,578,754 | 2026-09-03 17:08 | [60M,15,0], [40M,86400,9.989T] |

Public launch was 2026-07-01, so the genesis 6-constraint set ran for the first 10 days of mainnet. Full decoded log is in `data/owner-actions.json`. The page renders this as a timeline overlaid on the All indexed chart, and the collector must watch for new `OwnerActs` events (selector `0xcc0d556a`, and `0xa0188cdb` for min-fee changes) because the constraint set is expected to keep changing.

### 3.4 Where the fees go

For compute gas, `min(baseFee, minBaseFee)` goes to the infrastructure fee account and the remainder goes to the network fee account. Poster gas is paid at `baseFee` to the L1 pricer funds pool. The separate batch-poster reimbursements and L1 reward are L1-pricer mechanics, not part of the two compute destinations. Show all three L2 base-fee destinations live as a stacked bar, and the sampled account balances as counters (balance drops are withdrawals; annotate rather than hide).

### 3.5 L1 pricer (secondary section, collapsible)

`getL1BaseFeeEstimate` (price per L1 gas unit the pricer currently charges), `getL1PricingSurplus`, `getL1FeesAvailable`, `getL1PricingUnitsSinceUpdate`, `getLastL1PricingUpdateTime`, `getL1PricingEquilibrationUnits` (160 M), `getPerBatchGasCharge` (210 k), `getL1RewardRate` (10 wei). Explain: price adapts so collected L1 fees ≈ batch-posting cost; with blobs and brotli the cost per tx is tiny, so the price has converged near zero and the surplus is small (0.00019 ETH). Sampled every minute; no history before the collector started.

### 3.6 Internal transactions: `startBlock` and batch posting reports

Every L2 block's first transaction is an ArbOS internal tx (type `0x6a`, to `0x…0a4b05`):

- **`startBlock(l1BaseFee, l1BlockNumber, l2BlockNumber, timePassed)`**, selector `0x6bf6a42d`. `timePassed` is the `dt` the pricer uses, and it equals the header timestamp delta, so headers alone give exact replay inputs. `l1BaseFee` is reported as **0** by the sequencer on this chain (also visible in the sequencer feed), which is worth a footnote on the page.
- **`batchPostingReportV2(batchTimestamp, batchPosterAddress, batchNumber, batchCalldataLength, batchCalldataNonZeros, batchExtraGas, l1BaseFeeWei)`**, selector `0x9998269e`. One per L1 batch, delivered through the delayed inbox ~10 minutes after the batch lands on Ethereum, in bursts of a dozen or so. Each lives in its own 2-transaction block (startBlock + report), which is how to find them cheaply: filter headers for blocks with exactly two tx hashes, then fetch only those with full transactions. Observed cadence: a batch every 12–24 s, ~5,700/day, batch numbers ~201,900 on 2026-09-06.

What the report and its effective ArbOS state give:

- The **batch-posting cost ArbOS attributes to the batch**, not the batch poster's Ethereum receipt total. V1 reports use signed saturating addition of `perBatchGasCharge` and the reported `batchDataGas`. V2 reports start with calldata gas (4/16 per byte), keccak overhead, and two storage writes, then add `batchExtraGas` and the nonnegative effective `perBatchGasCharge`. ArbOS 50+ takes the maximum of that amount and `parentGasFloorPerToken × (calldataLength + 3 × calldataNonZeros + 172) + 21,000`. `l1BaseFeeWei × gasSpent` is the attributed wei cost. Example: 137 calldata bytes, 113 non-zero, extra gas 27,132, a 210 k per-batch charge, parent floor 10, and L1 base fee 0.0735 gwei produce 279,096 gas and 0.000020513556 ETH per batch, about 0.117 ETH/day at 5,700 batches.
- **Ethereum base fee history as seen by the chain**, batch cadence, blob usage proxy (`batchExtraGas`), and the batch poster address.
- The trigger for every L1-pricer update (`UpdateForBatchPosterSpending`), so `getLastL1PricingUpdateTime` jumps can be tied to specific batches.

The collector takes the ArbOS version from each block header and persists the report version, effective per-batch charge, parent floor, and calculation version with the raw report fields. That is enough to recompute an attributed cost after future calculation fixes. A truncated owner scan uses an archive state snapshot at its origin when available. Without one, it uses a current pinned snapshot only across ranges with no intervening parameter setter and refuses to guess across a setter.

Page use: a "poster fees vs. ArbOS-attributed batch-posting cost" panel, batch cadence sparkline, and the L1 base fee series. Poster fees are the user-fee stream collected into the L1 pricer pool; infrastructure and network compute fees are outside this comparison. Backfill cost: all headers (already planned) plus ~5,700 full-block fetches per day of history.

---

## 4. Page layout (an overview and four tabs)

Every network has five pages under one shell: a tab bar, one range control (`Live · 1h · 24h · 7d · 30d · 90d · All`) that drives every chart on every tab, the connection state, and the data and method footer. Live draws the block ring where a chart has one; a chart with only buckets draws the last hour.

1. **Overview** (`/{network}`): the gauge reads the whole price, base fee plus the tip of the last minute's median transaction (tippers and non-tippers alike, so the base fee alone while fewer than half tip, read off the tippers' quantiles otherwise), with the base fee and tip drawn as separate stretches of the ring, a dashed stretch to the 90th percentile tip, and the headline split into its two parts. Where tips are off or nobody tipped, it reads the base fee alone and says why. Beside it, the base fee chart at the shared range. Below, one live tile per drill-down and the latest owner action.
2. **Base fee** (`/{network}/base-fee`):
   - Hero: base fee and multiplier over floor, the block ring chart, block number, seconds since last block, rolling gas/s (10 s and 60 s), and base-fee execution illustrations for 21 k and 150 k child-chain gas in ETH and USD. These are fixed-gas illustrations, not guaranteed Nitro transaction totals; they exclude the parent-chain posting cost and say so beside the figures.
   - The pricer, live: on a constraint-model network, one card per constraint shows target, window, backlog (gas and "seconds of target"), and `x_i`, with client-side drain interpolation corrected on each poll. The cards sum to `x`, then `P4(x)`, then the base fee. On a legacy network, the live card and equation use the single legacy backlog, speed limit, inertia, and tolerance instead. An unknown model stays explicitly unavailable.
   - A one-paragraph model summary linking to the explainer (`/{network}/how-it-works`): constraint formula, Taylor-vs-exp plot and burst-vs-sustained animation, or the legacy speed limit, inertia, tolerance and single-backlog formula. Both keep the note on what a tip buys.
   - History: base fee (log scale) with floor line, stacked per-constraint contribution to `x`, gas/s vs. each target, backlog per constraint, and owner actions as markers. A zoom brush shares the x-axis across the group.
   - Owner actions: the decoded timeline.
3. **Priority fees** (`/{network}/priority-fees`): the live bid ladder, tips per block, the last hour's transactions and top contracts, then tip history at the shared range.
4. **Fast Feed** (`/{network}/fast-feed`, only on a chain that has one): the round selling now (who can buy, what the next round will cost, seats in use, latest sales), then price and sales round by round, buyers and renewals at the shared range, and what holding a seat cost over the last day, week and month.
5. **Fee flows** (`/{network}/fees`): fees per bucket by destination, and the L1 pricer: poster fees against ArbOS-attributed batch cost.

WebSocket connection state describes transport only. End-to-end data health is separate and uses sample age, observed-versus-indexed head lag, series coverage and completeness, degraded reasons, holes, RPC capacity, endpoint state, and the API notification listener where available. A connected socket does not imply healthy or current data.

Time labels are explicit near time-based views. Every viewer-facing time is local, and the shell says so once for every page. Owner actions and protocol-effective times show local time with UTC on hover. The wire format remains UTC as specified in `ARCHITECTURE.md`.

Visual rule: green-to-red is not a fee scale. The fee gauge uses a neutral sequential pressure ramp on a clearly labeled logarithmic context from 1× to 100× the floor. A high multiple is descriptive pressure, not inherently good, warning, or critical. Warning colors are reserved for actual data-quality states or an explicit user threshold. Everything must be legible on dark and light.

---

## 5. Data sources by resolution

| Series | 1h | 24h | 7d | 30d | 90d | All indexed | Source |
|---|---|---|---|---|---|---|---|
| Base fee per block | every block | 1-min buckets (min/avg/max) | 15-min buckets | 15-min buckets | 1-h buckets | 1-h buckets | `eth_feeHistory` (browser for the tail, collector for the rest) |
| Gas used per block, gas/s | every block | 1-min | 15-min | 15-min | 1-h | 1-h | `eth_getBlockByNumber(n,false)` batched (collector) |
| Backlog / `x_i` per constraint | every block | 1-min | 15-min | 15-min | 1-h | 1-h | **Replay** (§6), anchored to live `getGasPricingConstraints` samples |
| Constraint set | - | - | - | - | - | full | `eth_getLogs` on `0x…70` OwnerActs (collector, every 5 min) |
| L1 pricer, balances | 5 s live | 1-min samples | 15-min | 15-min | 1-h | 1-h | precompile / `eth_getBalance` (collector only; no backfill possible) |
| L1 batch cost, cadence, Ethereum base fee | per batch | per batch | 15-min | 15-min | 1-h | 1-h | `batchPostingReportV2` internal txs in 2-tx blocks (collector; fully backfillable) |

Volumes: 1h ≈ 38 k blocks, 24h ≈ 0.9 M, 30d ≈ 27 M, indexed history at the time of measurement ≈ 56 M and growing 0.9 M/day.

---

## 6. Architecture

Decision (2026-09-06): **the browser never calls an RPC.** All data, live and historical, comes from the gascurve backend. The collector is the single RPC client per network, so the public endpoint sees one well-paced IP regardless of how many viewers there are.

```
public RPC ──(≤4 calls/s, batched, one IP)──▶ collector (Go) ──▶ PostgreSQL ──▶ api (Go, REST + WebSocket) ──▶ web (Next.js)
```

- **collector**: per-network follower; 1 s tick samples head + precompile state, fetches missing headers in ≤100-item batches, replays the pricer with re-anchoring to sampled backlogs, folds buckets, reads OwnerActs logs and batch posting reports, runs a resumable backfill, emits `NOTIFY gascurve_live`.
- **api**: serves `Series`, `LiveSnapshot`, constraint history and the rest over REST, fans the live snapshot out to WebSocket clients (`/api/v1/ws`).
- **web**: renders the page, subscribes to the WebSocket, polls `/live` as a fallback.

The full contract (schema, endpoints, JSON shapes, WS protocol) lives in [ARCHITECTURE.md](ARCHITECTURE.md). The earlier browser-polls-RPC design is superseded; its rate-limit findings still drive the collector budget.

Repo: `tirante-dev/gascurve`, single repository, Go collector + api, Next.js web, released together.

## 7. Replay: reconstructing per-constraint backlogs

Inputs: per-block `(timestamp, gasUsed)`, receipt `gasUsedForL1`, the constraint set in force (with its starting backlogs) from `owner-actions.json`, the min base fee history.

```
state = startingBacklogs at the last owner action ≤ block
for block in order:
    dt = ts - prevTs
    for i: B_i = max(0, B_i - T_i*dt); x_i = B_i/(T_i*W_i)
    predictedBaseFee = minFee * P4(Σx_i)
    record B_i, x_i, predictedBaseFee, header.baseFee
    for i: B_i += gasUsed - gasUsedForL1      # Nitro compute gas
```

Known error sources, all to be surfaced in the "Data & method" footer:

1. Receipt completeness: the collector validates every block receipt set and refuses to treat missing `gasUsedForL1` as zero. Historical destination accounting remains unknown until the receipt-backed replay replaces that bucket.
2. Owner actions inside a block: the replay uses the log's transaction index and the action transaction's receipt. Gas before the action transaction is added to the old backlogs, then the reset is applied, then the action transaction and later gas are added to the reset backlogs.
3. Old headers without state: the decomposition before the collector's start is a pure replay validated only through base fee agreement. Because the two constraints have very different time constants, an alternative estimator exists: `x_24h ≈ rolling 60-s minimum of x` (the 15-s backlog drains to zero within seconds whenever demand < 60 M gas/s). Use it as a cross-check.
4. Blocks with equal timestamps get `dt = 0`; that is how ArbOS behaves too (`startBlock.timePassed` is the timestamp delta), so no correction and no interpolation is needed as long as per-block headers are used.
5. ArbOS version changes: the replay implements one model per block. The version bounds which models were available, while the sampled configuration or recorded constraint set identifies the one the chain ran. See §7.1.

### 7.1 Replay fidelity across ArbOS versions

**The version is in the header.** Nitro writes `HeaderInfo.ArbOSFormatVersion` into bytes 16 through 23 of a block's mix digest, so the ArbOS version in force at any historical block is already in every header the collector fetches. No archive state and no extra call is needed. Verified live on 2026-09-08: Robinhood block 64,714 has `mixHash` `0x…0033…` (ArbOS 51) and block 64,715 has `0x…003d…` (ArbOS 61). `internal/nitro` decodes it as `Header.ArbOSVersion`; the collector stores it per block and, as a range, per bucket.

**The transitions, recovered from headers alone** (coarse grid then bisection, `eth_getBlockByNumber` only):

| Chain | Block | UTC | ArbOS |
|---|---|---|---|
| Robinhood | 64,715 | 2026-06-16 22:19 | 51 → 61 |
| Arbitrum One | 22,207,817 | 2022-08-31 14:32 | 0 → 6 |
| Arbitrum One | 26,033,850 | 2022-09-22 19:55 | 6 → 7 |
| Arbitrum One | 45,670,163 | 2022-12-12 22:28 | 7 → 8 |
| Arbitrum One | 176,489,734 | 2024-02-01 20:01 | 10 → 11 |
| Arbitrum One | 190,301,731 | 2024-03-14 13:48 | 11 → 20 |
| Arbitrum One | 249,717,777 | 2024-09-03 17:00 | 20 → 31 |
| Arbitrum One | 257,061,351 | 2024-09-25 02:37 | 31 → 32 |
| Arbitrum One | 348,448,106 | 2025-06-17 23:05 | 32 → 40 |
| Arbitrum One | 419,260,688 | 2026-01-08 17:00 | 40 → 51 |
| Arbitrum One | 496,578,581 | 2026-08-20 17:00 | 51 → 61 |

The grid resolves one change per interval, so versions 9 and 10 sit inside the 45.6M-to-176.5M stretch without an exact block; nothing below ArbOS 50 is replayed with the constraint model anyway.

Two things follow immediately. Arbitrum One's constraint model starts at 419,260,688, so **everything below that block ran the legacy pricer** and a constraint replay there is not drift, it is the wrong model. And Arbitrum One's 51 → 61 upgrade is **inside the default 30-day `backfill_depth`**, so this is not a deep-history curiosity.

**The measurement.** `internal/collector/fidelity_test.go` (build tag `fidelity`, `make test-fidelity`) replays the constraint model over a window of real headers with `internal/pricer` and scores each block against the header that carries its fee, shifted by one exactly as the collector stores it. Arbitrum One is the controlled case: one `setGasPricingConstraints` at block 419,260,973 (six constraints, all starting backlogs 0), one `setMinimumL2BaseFee` at 419,260,697 (0.02 gwei), and **neither changed again** through the 51 → 61 upgrade. Same parameters, same traffic profile, one variable. A chain can still run the legacy model on ArbOS 50 or later when it has no constraint set, so this measurement does not cover a legacy replay merely because the version matches.

The starting backlogs come from one of two places, and the `Seed` column says which. A **floor**-seeded window starts at a block priced exactly at the floor, which puts every backlog under its own exponent threshold (`W_i·T_i/10_000`, at most 86.4 M gas on the 86,400 s constraint), so a seed of all zeros is wrong by at most that plus one block of gas; every constraint drains that in seconds, and the first 200 blocks are burned in and not scored either way. A **given** seed is read straight out of `getGasPricingConstraints` at the block before the window, which archive state serves for the last few minutes, and is ground truth. The harness also has a fitted-seed fallback for a window with neither; it does not converge reliably on six coupled constraints, so nothing here rests on one and the harness records the mode it used.

| Window | Chain | From, blocks | ArbOS | Seed | Peak fee | Scored | Bit-exact | Median | p99 | Max |
|---|---|---|---|---|---|---|---|---|---|---|
| `rh-arbos51` | Robinhood | 62,000, 2,000 | 51 | floor | 1.02× floor | 1,800 | 99.78% | 0 | 0 | 1 |
| `rh-cross-51-61` | Robinhood | 62,000, 5,000 | 51 → 61 | floor | 1.02× floor | 4,800 | 99.79% | 0 | 0 | 1 |
| `rh-arbos61` | Robinhood | 64,715, 2,000 | 61 | floor | 1.01× floor | 1,800 | 99.72% | 0 | 0 | 1 |
| `rh-arbos61-congested` | Robinhood | 57,860,310, 2,000 | 61 | given | 12.51× floor | 1,800 | 99.89% | 0 | 0 | 1 |
| `arb1-arbos51-early` | Arbitrum One | 420,009,996, 2,000 | 51 | floor | 1.06× floor | 1,800 | 100.00% | 0 | 0 | 0 |
| `arb1-arbos51-late` | Arbitrum One | 496,511,772, 2,000 | 51 | floor | 1.04× floor | 1,800 | 99.72% | 0 | 0 | 48 |
| `arb1-cross-51-61` | Arbitrum One | 496,576,465, 4,000 | 51 → 61 | floor | 1.14× floor | 3,800 | 99.66% | 0 | 0 | 52 |
| `arb1-arbos61` | Arbitrum One | 496,582,627, 2,000 | 61 | floor | 1.11× floor | 1,800 | 99.94% | 0 | 0 | 1 |
| `arb1-arbos61-recent` | Arbitrum One | 502,903,332, 2,000 | 61 | floor | 1.18× floor | 1,800 | 99.89% | 0 | 0 | 24 |

Measured on 2026-09-08. `scored` is the window less its burn-in; `bit-exact` is the share of blocks whose predicted fee equalled the header exactly; the error columns are `|predicted - actual| * 10_000 / actual`.

**The answer is that it is fine, and the crossing is not the hard part.** Median error is 0 bips everywhere and p99 is 0 bips everywhere: the replay reproduces the chain exactly for well over 99% of blocks on both sides of the boundary and through it. Crossing the boundary costs nothing measurable. On Arbitrum One, where the constraint set and floor are identical either side, the crossing window's worst block (52 bips, 0.5%) is no worse than the pure ArbOS 51 window just below it (48 bips), and both are worse than the pure ArbOS 61 windows. That is the signature of unanchored replay drift, which grows with the distance from a known starting state, not of a model change: a model change would move the median, and the median does not move.

`rh-arbos61-congested` is the window that rules out the obvious objection to the rest. The others sit within a couple of percent of the floor, where `P4(x)` is nearly linear and a changed polynomial would barely show. That one starts from backlogs read out of the precompile at block 57,860,309 and runs at up to 12.5 times the floor, where the fee grows like `x⁴/24`, and it is 99.89% bit-exact with a maximum error of 1 bip.

What cannot be measured is ArbOS 51 under real congestion: neither chain was congested while running it (Robinhood's ArbOS 51 era ended before its public launch, and Arbitrum One stayed within 6% of the floor). That is a limit of the chain history rather than of the method, and it is the one thing the table does not settle.

**Re-running it.** Windows are JSON; the recorded constraint set comes from the owner-action history, never from a live call, since a live call reports today's set:

```bash
make test-fidelity FIDELITY_URL=https://arb1.arbitrum.io/rpc FIDELITY_CPS=4 \
  FIDELITY_WINDOWS='[{"name":"arb1-61","from":496582627,"blocks":2000,"burn":200,
    "targets":[60000000,41000000,29000000,20000000,14000000,10000000],
    "windows":[9,52,329,2105,13485,86400],"seed":[0,0,0,0,0,0],"minFee":"20000000"}]'
```

**What the collector does with it.** `internal/pricer` records what this measurement covers: the pricing model and versions replayed (`pricer.VerifiedVersions(pricer.ModelConstraints)`) and, separately, the upgrades replayed straight through (`51 → 61`). A crossing earns its own entry because carrying backlogs through an ArbOS upgrade is the thing in question, not either version alone; two measured versions on their own do not make the crossing between them measured. Both are sets rather than ranges, since a model and version combination nobody has run is one nobody has checked. Three consequences:

- **Refuse, do not guess.** A replay holding a constraint set that meets a block whose header says ArbOS is below 50 stops. The range is recorded as a missing range with reason `unsupported model` and left unpriced, the same answer a range with no state to replay from gets. This is the case Arbitrum One below block 419,260,688 falls into, and it is the one place the old warning understated the problem: that stretch was never drift, it was a different model.
- **Carry the caveat, and only where it is one.** Every block row stores its version and every bucket the range of versions folded into it. Fidelity is keyed by the actual pricing model as well as that version. `/series` reports `arbosVersionMin`, `arbosVersionMax` and a `replayFidelity` of `verified` (the measurement covers that model and version, spanning `51 → 61` included), `boundary` (it spans an upgrade nobody replayed through), `unverified` (one model and version combination, unmeasured) or `unknown` (a block recorded no version). The web app marks `boundary` and `unverified` with a counter-hatch and a caption. `unknown` draws plainly, because it is most of a database written before the version was stored and shading all of it would say something the data does not, and a constraint-model `51 → 61` span draws plainly because the table above says it may.
- **An upgrade is self-announcing.** `/live` reports `arbosVersion` and `replayFidelity` from the sampled head, so the day a chain moves to a version nobody has measured, the site says so without a redeploy.

**For an operator staring at a nine-day genesis backfill**, the practical answer on Robinhood is: believe all of it. The chain has run ArbOS 51 and 61 only, both measured, with the one crossing between them measured too, so no bucket the backfill produces is marked. On Arbitrum One, believe everything from block 419,260,688 up; below that the collector will decline to reconstruct rather than hand back numbers from the wrong model.

---

## 8. Risks and open questions

- **Collector budget on the public RPC**: the limiter counts calls, and exact reconstruction needs one header call plus one receipt call per block. Public endpoints are paced sequentially, so deep recomputation can take substantially longer than wall-clock history. Use a dedicated archive endpoint for a timely full repair, or run a Nitro follower node.
- **Limiter semantics** are inferred, not documented. Log every 429 with timestamp and calls-in-last-10-s so the real window can be fitted from data.
- **Constraint set changes** must be handled without redeploy: the page reads the constraint set from `meta.json` and the live call, renders N cards, and shows a "parameters changed at block …" banner within a minute.
- **ArbOS upgrades** could change `P4` or the model (multi-gas constraints are already in the code). The version behind every block is recorded from its header and carried into the api (§7.1), while the sampled configuration or recorded constraint set identifies the model. An unmeasured combination is reported as such rather than assumed to behave like its predecessor. What remains open is the measurement itself: it covers the constraint-model versions in `pricer.VerifiedVersions(pricer.ModelConstraints)` and has to be repeated for each new combination.
- **USD pricing** needs an external API; keep optional. A true zero displays as `$0.00`. Any valid nonzero amount below one cent displays as `<$0.01`, so formatting never turns a small charge into an apparent zero.
- **Fee-account balances** are a proxy for fees collected; withdrawals break it. Prefer `Σ gasUsed × baseFee` from headers for "fees/day", use balances only as a live counter.

---

## 9. Milestones

1. `shared/pricer.ts` + unit tests against recorded live values. Browser-only page: hero strip, live constraint cards, 1h chart from `eth_feeHistory`, tail fill, back-off. (Ships without a collector; 24h+ tabs disabled.)
2. Collector: follow head, state samples, replay with re-anchoring, 24h rollup, publish to R2. Enable 24h tab.
3. Backfill 30 days of headers + indexed base fee history; 30d and All indexed tabs; owner-action timeline; explainer section with Taylor plot and burst-vs-sustained simulation.
4. Fee flows + L1 pricer sections; rate-limit telemetry; polish for mobile.

---

## Appendix A — RPC cheat sheet

Precompiles: ArbGasInfo `0x…6C`, ArbOwnerPublic `0x…6B`, ArbSys `0x…64`, ArbAggregator `0x…6D`, ArbOwner `0x…70` (logs only).

```
ArbGasInfo.getGasPricingConstraints()  → uint64[3][]   [target gas/s, window s, LIVE backlog]
ArbGasInfo.getPricesInWei()            → (perL2Tx, weiPerL1CalldataByte, weiPerL2Storage,
                                           perArbGasBase, perArbGasCongestion, perArbGasTotal)
                                           NB: docs list this tuple in the wrong order; this is nitro's order.
ArbGasInfo.getMinimumGasPrice()        → wei
ArbGasInfo.getL1BaseFeeEstimate()      → wei per L1 gas unit (price the L1 pricer charges)
ArbGasInfo.getL1PricingSurplus()       → int256 wei
ArbGasInfo.getL1FeesAvailable / getL1PricingUnitsSinceUpdate / getLastL1PricingUpdateTime
ArbOwnerPublic.getNetworkFeeAccount / getInfraFeeAccount
ArbSys.arbOSVersion()                  → 55 + ArbOS version
OwnerActs topic0 = 0x3c9e6a772755407311e3b35b3ee56799df8f87395941b3a658eee9e08a67ebda
  method selectors: setGasPricingConstraints 0xcc0d556a, setMinimumL2BaseFee 0xa0188cdb,
  setSpeedLimit 0x4d7a060d, setL1PricePerUnit 0x2b352fae, scheduleArbOSUpgrade 0xe388b381
eth_feeHistory(count ≤ 1024, newest, [])  → baseFeePerGas exact; ignore gasUsedRatio
eth_getBlockByNumber(n, false)            → timestamp, gasUsed, baseFeePerGas, l1BlockNumber
internal tx (type 0x6a) selectors        → startBlock 0x6bf6a42d, batchPostingReportV2 0x9998269e
```

## Appendix B — Live snapshot used for the worked example (2026-09-06 07:20 UTC)

```
constraints      [60,000,000, 15, 3,111,506]  [40,000,000, 86,400, 11,194,391,810,886]
x                0.00346 + 3.2391 = 3.2426
P4(x)            19.79      (e^x would be 25.6)
minBaseFee       0.02 gwei  → predicted 0.3958 gwei, observed 0.3997 gwei
gas/s (recent)   ~37–40 M   (24h target 40 M → backlog roughly flat; 24h backlog ≈ 78 h of target)
fee split        0.02 gwei → infra account, 0.38 gwei → network account (95%)
L1 price/unit    0.0024 gwei, gasUsedForL1 = 0 on a normal 68-byte-calldata tx
```
