"use client";

import { memo, useMemo, type ReactNode } from "react";
import { Bar, CartesianGrid, ComposedChart, Line, ReferenceLine, ResponsiveContainer, Tooltip, XAxis, YAxis } from "recharts";
import { useTicker } from "@/hooks/useTicker";
import { mergeSales, pricedSeats, priceMove, roundAxis, roundRows, salePhase, type RoundRow } from "@/lib/fastFeed";
import { formatTokenAmount, roundCountdown, shareOf, tokenAmountNumber } from "@/lib/pga";
import { timeTicks } from "@/lib/pgaHistory";
import type { EthUsd, FastFeed, FastFeedHistory, TicketSale } from "@/types";
import { formatAgo, formatDateTime, formatInteger, formatPercent, formatSignificant, formatTick, formatUsd, freshUsdPrice, isEthPriced, shortAddress, withUsd } from "@/utils/format";
import { ChartTooltip, type TooltipRow } from "./ChartTooltip";
import { Card, ChartFrame, Label, Legend, Stat, Term, TIME_AXIS_RIGHT, type NoteAlign } from "./primitives";
import { RangeSelection, TimeZoomControls, TimeZoomSurface, useTimeZoomChart } from "./TimeZoom";
import { Usd } from "./Usd";

const TICKETS_COLOR = "var(--series-4)";
const PRICE_COLOR = "var(--series-2)";
const SALES_SHOWN = 8;
const DAY_S = 86_400;

export type FeedQuote = { ethUsd: EthUsd | null; nowMs: number };

/** A token amount in dollars, nothing for a token that is not ETH. */
function TokenUsd({ raw, token, decimals, quote, align = "start", alignSm = "start" }: { raw: string; token: string; decimals: number; quote: FeedQuote; align?: NoteAlign; alignSm?: NoteAlign }) {
  if (!isEthPriced(token)) return null;
  return <Usd eth={tokenAmountNumber(raw, decimals)} ethUsd={quote.ethUsd} nowMs={quote.nowMs} formatEth={(v) => formatSignificant(v, 4)} unit={token} align={align} alignSm={alignSm} />;
}

function AddressLink({ address, explorerUrl }: { address: string; explorerUrl?: string }) {
  if (!explorerUrl) return <span title={address}>{shortAddress(address)}</span>;
  return (
    <a className="text-accent underline-offset-2 hover:underline" href={`${explorerUrl}/address/${address}`} title={address} target="_blank" rel="noreferrer">
      {shortAddress(address)}
    </a>
  );
}

/** Tickets sold against the cap, with the target the price steers toward marked on it. */
function SoldMeter({ feed }: { feed: FastFeed }) {
  if (feed.roundMax <= 0) return null;
  const at = (n: number) => `${Math.min(100, (n / feed.roundMax) * 100)}%`;
  return (
    <div className="mt-4">
      <div className="relative h-2 rounded-full bg-hairline" role="img" aria-label={`${formatInteger(feed.roundSold)} of at most ${formatInteger(feed.roundMax)} tickets sold, target ${formatInteger(feed.roundTarget)}`}>
        <div className="h-full rounded-full" style={{ width: at(feed.roundSold), background: TICKETS_COLOR }} />
        <div className="absolute -inset-y-1 w-0.5 bg-ink" style={{ left: at(feed.roundTarget) }} />
      </div>
      <p className="mt-2 text-xs text-ink-3">
        The mark is the target, {formatInteger(feed.roundTarget)}. Selling more raises the next round&apos;s price, selling fewer lowers it.
      </p>
    </div>
  );
}

function NextPrice({ feed }: { feed: FastFeed }) {
  const label = (
    <Term lines={["what a ticket costs next round if nothing more sells in this one, and up to what if it sells out", "computed with the ticket contract's own formula, so every sale moves it"]} align="end" alignSm="start">Next round, so far</Term>
  );
  if (!feed.nextPrice || !feed.nextPriceMax)
    return <Stat label={label} size="sm" value="n/a" hint={feed.updateQueued ? "the owner has queued a change to the sale" : "not read yet"} />;
  return (
    <Stat
      label={label}
      size="sm"
      value={formatTokenAmount(feed.nextPrice, feed.decimals)}
      unit={feed.token}
      hint={
        `${priceMove(feed.nextPrice, feed.price)}, up to ${formatTokenAmount(feed.nextPriceMax, feed.decimals)}`
      }
    />
  );
}

/** The round selling now. Its own component, because the countdowns tick every second. */
export function RoundCard({ feed, explorerUrl, quote }: { feed: FastFeed; explorerUrl?: string; quote: FeedQuote }) {
  const now = useTicker(1000);
  const left = roundCountdown(feed.roundEndAt, now);
  const phase = salePhase(feed, now);
  const usd = (raw: string, align: NoteAlign, alignSm: NoteAlign) => <TokenUsd raw={raw} token={feed.token} decimals={feed.decimals} quote={quote} align={align} alignSm={alignSm} />;
  return (
    <Card>
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <Label>Tickets for round {formatInteger(feed.round + 1)}</Label>
        <span className="num text-xs text-ink-2">{left === null ? "round over, reading the next" : `round ${formatInteger(feed.round)} ends in ${left}`}</span>
      </div>
      {phase ? (
        <p className="mt-2 text-sm text-ink-2">
          {phase.phase === "holders" ? (
            <>
              Holders only: this round&apos;s ticket holders can renew, everyone else can buy in <span className="num text-ink">{phase.left}</span>.
            </>
          ) : (
            "Open to everyone."
          )}
        </p>
      ) : null}
      <div className="mt-3 grid grid-cols-2 gap-4 sm:grid-cols-4">
        <Stat label="Ticket price" size="sm" value={formatTokenAmount(feed.price, feed.decimals)} unit={feed.token} hint={usd(feed.price, "start", "start")} />
        <NextPrice feed={feed} />
        <Stat label="Sold this round" size="sm" value={formatInteger(feed.roundSold)} hint={`${formatInteger(Math.max(0, feed.roundMax - feed.roundSold))} left before the cap`} />
        <Stat
          label={<Term lines={["tickets sold last round, which give access during this one"]} align="end">Seats now</Term>}
          size="sm"
          value={feed.active ? formatInteger(feed.active.tickets) : "n/a"}
          hint={feed.active ? `${formatInteger(feed.active.buyers)} holders` : "reading past sales"}
        />
      </div>
      <SoldMeter feed={feed} />
      {feed.totals ? (
        <div className="mt-4 grid grid-cols-2 gap-4 border-t border-hairline pt-4 sm:grid-cols-4">
          <Stat label="Revenue, last 24 h" size="sm" value={formatTokenAmount(feed.totals.dayRevenue, feed.decimals)} unit={feed.token} hint={usd(feed.totals.dayRevenue, "start", "start")} />
          <Stat label="Revenue, all time" size="sm" value={formatTokenAmount(feed.totals.revenue, feed.decimals)} unit={feed.token} hint={usd(feed.totals.revenue, "end", "start")} />
          <Stat label="Tickets, all time" size="sm" value={formatInteger(feed.totals.tickets)} />
          <Stat label="Buyers, all time" size="sm" value={formatInteger(feed.totals.buyers)} />
        </div>
      ) : null}
      {explorerUrl ? (
        <a className="mt-3 inline-block text-xs text-accent underline-offset-2 hover:underline" href={`${explorerUrl}/address/${feed.contract}`} target="_blank" rel="noreferrer">
          Ticket contract
        </a>
      ) : null}
    </Card>
  );
}

/** The newest purchases: the live ones ahead of those the history brought. `known` says an empty list means no sale. */
export function SalesCard({ live, fetched, known, explorerUrl }: { live: TicketSale[]; fetched: TicketSale[]; known: boolean; explorerUrl?: string }) {
  const now = useTicker(1000);
  const sales = useMemo(() => mergeSales(live, fetched, SALES_SHOWN), [live, fetched]);
  return (
    <Card>
      <Label>Latest sales</Label>
      {sales.length === 0 ? (
        <p className="mt-3 text-sm text-ink-2">{known ? "No sale recorded yet." : "Reading past sales."}</p>
      ) : (
        <div className="overflow-x-auto">
        <table className="mt-3 w-full text-xs sm:text-sm">
          <thead className="text-left text-xs text-ink-3">
            <tr>
              <th scope="col" className="pb-1 font-normal">Buyer</th>
              <th scope="col" className="pb-1 pl-3 text-right font-normal">Round</th>
              <th scope="col" className="pb-1 pl-3 text-right font-normal">Tickets</th>
              <th scope="col" className="pb-1 pl-3 text-right font-normal">When</th>
            </tr>
          </thead>
          <tbody>
            {sales.map((s) => {
              const ago = formatAgo(Math.max(0, Math.floor((now - Date.parse(s.at)) / 1000)));
              return (
                <tr key={`${s.txHash}:${s.logIndex}`} className="whitespace-nowrap border-t border-hairline">
                  <td className="num py-1">
                    <AddressLink address={s.buyer} explorerUrl={explorerUrl} />
                  </td>
                  <td className="num py-1 pl-3 text-right text-ink-2">{formatInteger(s.round)}</td>
                  <td className="num py-1 pl-3 text-right text-ink">{s.wanted !== null && s.wanted > s.tickets ? `${formatInteger(s.tickets)} of ${formatInteger(s.wanted)}` : formatInteger(s.tickets)}</td>
                  <td className="num py-1 pl-3 text-right text-ink-2">
                    {explorerUrl ? (
                      <a className="text-accent underline-offset-2 hover:underline" href={`${explorerUrl}/tx/${s.txHash}`} target="_blank" rel="noreferrer" aria-label={`Purchase by ${shortAddress(s.buyer)} in round ${formatInteger(s.round)}, ${ago}`}>
                        {ago}
                      </a>
                    ) : (
                      ago
                    )}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
        </div>
      )}
    </Card>
  );
}

/** `price` is dollars per ETH, or null to leave the token alone. */
function roundTooltip(token: string, price: number | null): TooltipRow[] {
  const amount = (v: unknown) => (typeof v === "number" ? withUsd(formatSignificant(v, 4), v, price) : "no sale");
  return [
    { label: "tickets sold a round", color: TICKETS_COLOR, kind: "rect", value: (r) => formatSignificant(Number(r.tickets), 3) },
    { label: `ticket price, ${token}`, color: PRICE_COLOR, value: (r) => (r.priceMin === r.priceMax ? amount(r.priceMax) : `${amount(r.priceMin)} to ${amount(r.priceMax)}`) },
    { label: "buyers a round", value: (r) => formatSignificant(Number(r.buyers), 3) },
    { label: "bought by last round's holders", value: (r) => (typeof r.renewed === "number" ? formatPercent(r.renewed) : "n/a") },
  ];
}

function roundNote(row: Record<string, unknown>): string {
  const first = Number(row.round);
  const rounds = Number(row.rounds);
  return rounds > 1 ? `rounds ${formatInteger(first)} to ${formatInteger(first + rounds - 1)}` : `round ${formatInteger(first)}`;
}

const RoundsChart = memo(function RoundsChart({ history, rows, target, phrase, price }: { history: FastFeedHistory; rows: RoundRow[]; target: number | null; phrase: string; price: number | null }) {
  const tooltip = useMemo(() => roundTooltip(history.token, price), [history.token, price]);
  const zoom = useTimeZoomChart();
  const start = rows[0].t;
  const axis = roundAxis(rows, history.roundSeconds)?.axis;
  const end = axis?.[1] ?? start;
  const priced = rows.filter((r) => r.priceMax !== null).length;
  return (
    <ChartFrame height={240} minWidth={320} label={`Fast Feed tickets sold and ticket price by round, ${phrase}`}>
      <TimeZoomSurface zoom={zoom}>
        <ResponsiveContainer width="100%" height="100%">
          <ComposedChart data={rows} barCategoryGap="15%" margin={{ top: 8, right: TIME_AXIS_RIGHT, bottom: 2, left: 0 }}>
            <CartesianGrid vertical={false} />
            <XAxis dataKey="t" type="number" domain={axis} ticks={timeTicks(start, end)} interval={0} tickFormatter={(t: number) => formatTick(t, end - start)} tickLine axisLine={false} height={18} />
            <YAxis yAxisId="tickets" allowDecimals={false} domain={[0, (max: number) => Math.max(max, target ?? 0)]} tickLine={false} axisLine={false} width={40} />
            <YAxis yAxisId="price" orientation="right" tickFormatter={(v: number) => formatSignificant(v, 3)} tickLine={false} axisLine={false} width={56} />
            <Tooltip isAnimationActive={false} cursor={{ fillOpacity: 0.12 }} content={(props) => <ChartTooltip {...props} title={formatDateTime} rows={tooltip} note={roundNote} />} />
            <Bar yAxisId="tickets" dataKey="tickets" fill={TICKETS_COLOR} fillOpacity={0.6} isAnimationActive={false} />
            {target === null ? null : <ReferenceLine yAxisId="tickets" y={target} stroke="var(--ink-2)" strokeDasharray="4 3" />}
            <Line yAxisId="price" dataKey="priceMax" type="step" stroke={PRICE_COLOR} strokeWidth={2} dot={priced === 1 ? { r: 3 } : false} connectNulls isAnimationActive={false} />
          </ComposedChart>
        </ResponsiveContainer>
      </TimeZoomSurface>
    </ChartFrame>
  );
});

/** Tickets sold against the target, with the price each round charged. `target` is the one in force now. */
export function RoundsCard({ history, target, phrase, quote }: { history: FastFeedHistory; target: number | null; phrase: string; quote: FeedQuote }) {
  const rows = useMemo(() => roundRows(history), [history]);
  const { total, token, decimals } = history;
  const price = isEthPriced(token) ? freshUsdPrice(quote.ethUsd, quote.nowMs) : null;
  const folded = rows.length > 0 && rows[0].rounds > 1;
  const revenue = tokenAmountNumber(total.revenue, decimals);
  return (
    <RangeSelection domain={roundAxis(rows, history.roundSeconds)?.selects ?? null} resolution="1h">
      <Card>
        <TimeZoomControls className="mb-3" />
        <div className="flex flex-wrap items-baseline justify-between gap-2">
          <Label>Tickets and price{folded ? `, averaged over ${formatInteger(rows[0].rounds)} rounds` : ""}</Label>
          <span className="num text-xs text-ink-2">
            {formatInteger(total.tickets)} tickets, {withUsd(`${formatTokenAmount(total.revenue, decimals)} ${token}`, revenue, price)}
          </span>
        </div>
        {total.tickets === 0 ? (
          <p className="mt-3 text-sm text-ink-2">No tickets were sold in these rounds.</p>
        ) : (
          <div className="mt-3 space-y-2">
            <Legend
              items={[
                { label: "tickets sold, left axis", color: TICKETS_COLOR, kind: "rect" },
                ...(target === null ? [] : [{ label: "target now", color: "var(--ink-2)", kind: "dash" as const }]),
                { label: `${folded ? "highest ticket price" : "ticket price"}, ${token}, right axis`, color: PRICE_COLOR },
              ]}
            />
            <RoundsChart history={history} rows={rows} target={target} phrase={phrase} price={price} />
          </div>
        )}
      </Card>
    </RangeSelection>
  );
}

/** Who bought, how many came back, and what they asked for and did not get. `everything` is a history with no before. */
export function BuyersCard({ history, explorerUrl, quote, everything }: { history: FastFeedHistory; explorerUrl?: string; quote: FeedQuote; everything: boolean }) {
  const { total, topBuyers, token, decimals } = history;
  const price = isEthPriced(token) ? freshUsdPrice(quote.ethUsd, quote.nowMs) : null;
  const top5 = topBuyers.slice(0, 5).reduce((sum, b) => sum + b.tickets, 0);
  const unfilled = total.wanted === null ? null : Math.max(0, total.wanted - total.tickets);
  return (
    <Card>
      <div className="grid grid-cols-2 gap-4 sm:grid-cols-3 lg:grid-cols-5">
        <Stat label="Buyers" size="sm" value={formatInteger(total.buyers)} hint={everything ? undefined : `${formatInteger(total.newBuyers)} bought for the first time`} />
        <Stat
          label={<Term lines={["tickets bought by an address that held one from the round before", "counted up to the number it held then"]} alignSm="start" align="end">Renewals</Term>}
          size="sm"
          value={shareOf(total.renewed, total.tickets)}
          hint="of tickets sold"
        />
        <Stat label="Top 5 buyers" size="sm" value={shareOf(top5, total.tickets)} hint="of tickets sold" />
        <Stat label={<Term lines={["each ticket is bought for an API key, one connection a ticket", "one address can buy for many keys"]} align="end" alignSm="start">API keys</Term>} size="sm" value={total.keys === null ? "n/a" : formatInteger(total.keys)} hint={total.keys === null ? "rereading past sales" : undefined} />
        <Stat
          label={<Term lines={["tickets asked for beyond what the round had left, on orders filled in part", "an order refused outright leaves no record, so it is not counted"]} alignSm="end">Unfilled demand</Term>}
          size="sm"
          value={unfilled === null ? "n/a" : formatInteger(unfilled)}
          unit={unfilled === null ? undefined : "tickets"}
          hint={unfilled === null ? "rereading past sales" : undefined}
        />
      </div>
      {topBuyers.length === 0 ? null : (
        <div className="overflow-x-auto">
          <table className="mt-4 w-full text-xs sm:text-sm">
            <caption className="pb-1 text-left text-xs text-ink-3">Largest buyers by tickets</caption>
            <thead className="text-left text-xs text-ink-3">
              <tr>
                <th scope="col" className="pb-1 font-normal">Buyer</th>
                <th scope="col" className="pb-1 pl-3 text-right font-normal">Tickets</th>
                <th scope="col" className="pb-1 pl-3 text-right font-normal">Share</th>
                <th scope="col" className="hidden pb-1 pl-3 text-right font-normal sm:table-cell">Rounds</th>
                <th scope="col" className="pb-1 pl-3 text-right font-normal">Spent, {token}</th>
                <th scope="col" className="hidden pb-1 pl-3 text-right font-normal sm:table-cell">Last bought</th>
              </tr>
            </thead>
            <tbody>
              {topBuyers.map((b) => (
                <tr key={b.address} className="whitespace-nowrap border-t border-hairline">
                  <td className="num py-1">
                    <AddressLink address={b.address} explorerUrl={explorerUrl} />
                  </td>
                  <td className="num py-1 pl-3 text-right text-ink">{formatInteger(b.tickets)}</td>
                  <td className="num py-1 pl-3 text-right text-ink-2">{shareOf(b.tickets, total.tickets)}</td>
                  <td className="num hidden py-1 pl-3 text-right text-ink-2 sm:table-cell">
                    {formatInteger(b.rounds)} of {formatInteger(total.rounds)}
                  </td>
                  <td className="num py-1 pl-3 text-right text-ink-2">
                    {formatTokenAmount(b.spent, decimals)}
                    {price === null ? null : <span className="hidden sm:inline"> ({formatUsd(tokenAmountNumber(b.spent, decimals) * price)})</span>}
                  </td>
                  <td className="num hidden py-1 pl-3 text-right text-ink-2 sm:table-cell">round {formatInteger(b.lastRound)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Card>
  );
}

/** What one ticket in every finished round of the last day, week and month cost, whatever range the page shows. */
export function SeatCard({ history, quote }: { history: FastFeedHistory; quote: FeedQuote }) {
  const { token, decimals } = history;
  const costs = pricedSeats(history.seatCosts);
  const hint = (c: (typeof costs)[number], i: number): ReactNode => (
    <>
      <TokenUsd raw={c.cost} token={token} decimals={decimals} quote={quote} align={i % 2 === 1 ? "end" : "start"} alignSm={i % 3 === 2 ? "end" : "start"} />
      {c.priced === c.rounds ? `${formatInteger(c.rounds)} ${c.rounds === 1 ? "round" : "rounds"}` : `${formatInteger(c.priced)} of ${formatInteger(c.rounds)} rounds had a sale`}
    </>
  );
  return (
    <Card>
      <p className="max-w-[65ch] text-sm text-ink-2">One ticket bought in every finished round, at the price that round charged.</p>
      {costs.length === 0 ? (
        <p className="mt-3 text-sm text-ink-2">Too few recent rounds had a sale to price a seat.</p>
      ) : (
        <div className="mt-3 grid grid-cols-2 gap-4 sm:grid-cols-3">
          {costs.map((c, i) => (
            <Stat key={c.seconds} label={c.seconds === DAY_S ? "Last 24 hours" : `Last ${formatInteger(c.seconds / DAY_S)} days`} size="sm" value={formatTokenAmount(c.cost, decimals)} unit={token} hint={hint(c, i)} />
          ))}
        </div>
      )}
    </Card>
  );
}
