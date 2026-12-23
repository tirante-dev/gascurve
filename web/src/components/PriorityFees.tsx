"use client";

import { memo, useMemo } from "react";
import { Bar, BarChart, CartesianGrid, ResponsiveContainer, Tooltip, XAxis, YAxis } from "recharts";
import { useTicker } from "@/hooks/useTicker";
import { formatTipPrice, formatTokenAmount, roundCountdown, shareOf, TIP_BAR_S, TIP_WINDOW_S, tipBars, tipBarsEnd, tipOverBase, tokenAmountNumber, type TipBar } from "@/lib/pga";
import type { ActivityWindow, BlockPoint, ContractActivity, EthUsd, FastFeed, LiveSnapshot } from "@/types";
import { formatEth, formatInteger, formatSignificant, formatUsd, freshUsdPrice, isEthPriced, shortAddress, weiToEthNumber, withUsd } from "@/utils/format";
import { ChartTooltip, type TooltipRow } from "./ChartTooltip";
import { Card, ChartFrame, Label, Section, Stat, Term, TIME_AXIS_RIGHT, type NoteAlign } from "./primitives";
import { RangeSelection, TimeZoomSurface, useTimeZoomChart, type TimeDomain } from "./TimeZoom";
import { Usd } from "./Usd";

const TIP_COLOR = "var(--series-1)";

/** `price` is dollars per ETH, or null to leave the tips in µETH alone. */
function tipTooltip(price: number | null): TooltipRow[] {
  return [
    { label: "µETH of tips", color: TIP_COLOR, kind: "rect", value: (r) => withUsd(formatSignificant(Number(r.tips), 3), Number(r.tips) / 1e6, price) },
  { label: "highest tip", value: (r) => formatTipPrice(String(r.max)) },
    { label: "transactions tipped", value: (r) => `${formatInteger(Number(r.tipped))} of ${formatInteger(Number(r.txs))}` },
  ];
}

/** Each bar is drawn across its own two seconds, so the frame ends where the newest one does. */
const BAR_DOMAIN: TimeDomain = [-TIP_WINDOW_S, 0];

const barTitle = (x: number) => (x === 0 ? "now" : `${-x} s ago`);

/** Every percentile the bid table shows, with what a reader would use it for. */
const LADDER = [
  { key: "p25", label: "25%" },
  { key: "p50", label: "50%" },
  { key: "p75", label: "75%" },
  { key: "p90", label: "90%" },
  { key: "p99", label: "99%" },
  { key: "max", label: "highest" },
] as const;

/**
 * The tip it took to outbid each share of tipping transactions over a window: the last 60 s live, or the
 * page's range. `baseFee` is the base fee now, so a ladder over a long range reads against today's price.
 */
export function BidLadder({ minute, baseFee, window = "last 60 s" }: { minute: ActivityWindow | null; baseFee: string | null; window?: string }) {
  return (
    <Card>
      <Label>
        <Term lines={["the tip you need to bid more than this share of tipping transactions", "tips are per unit of gas, on top of the base fee, from the blocks of that time"]}>{`What to bid, ${window}`}</Term>
      </Label>
      {minute?.tipPrice ? (
        <table className="mt-3 w-full text-sm">
          <thead className="text-left text-xs text-ink-3">
            <tr>
              <th className="pb-1 font-normal">Outbids</th>
              <th className="pb-1 text-right font-normal">Tip</th>
              {baseFee === null ? null : <th className="pb-1 text-right font-normal">Over base fee now</th>}
            </tr>
          </thead>
          <tbody>
            {LADDER.map(({ key, label }) => (
              <tr key={key} className="border-t border-hairline">
                <td className="py-1 text-ink-2">{label}</td>
                <td className="num py-1 text-right text-ink">{formatTipPrice(minute.tipPrice![key])}</td>
                {baseFee === null ? null : <td className="num py-1 text-right text-ink-2">{tipOverBase(minute.tipPrice![key], baseFee)}</td>}
              </tr>
            ))}
          </tbody>
        </table>
      ) : (
        <p className="mt-3 text-sm text-ink-2">{minute ? `Nobody tipped in the ${window}. The base fee alone gets a transaction in.` : "Collecting the first minute."}</p>
      )}
    </Card>
  );
}

const TipChart = memo(function TipChart({ bars, price }: { bars: TipBar[]; price: number | null }) {
  const total = bars.reduce((sum, b) => sum + b.tips, 0);
  const rows = useMemo(() => tipTooltip(price), [price]);
  const zoom = useTimeZoomChart();
  return (
    <ChartFrame height={200} minWidth={320} label={`Tips paid over the last ${TIP_WINDOW_S} seconds, ${formatSignificant(total, 3)} millionths of an ETH in all`}>
      <TimeZoomSurface zoom={zoom}>
        <ResponsiveContainer width="100%" height="100%">
          <BarChart data={bars} barCategoryGap="20%" margin={{ top: 8, right: TIME_AXIS_RIGHT, bottom: 2, left: 0 }}>
            <CartesianGrid vertical={false} />
            <XAxis dataKey="x" tickFormatter={(x: number) => (x === 0 ? "now" : `${x} s`)} ticks={[-90, -60, -30, 0]} interval={0} tickLine axisLine={false} height={18} />
            <YAxis tickFormatter={(v: number) => (v >= 1000 ? `${formatSignificant(v / 1000, 3)}k` : formatSignificant(v, 3))} tickLine={false} axisLine={false} width={44} />
            <Tooltip isAnimationActive={false} cursor={{ fillOpacity: 0.12 }} content={(props) => <ChartTooltip {...props} title={barTitle} rows={rows} />} />
            <Bar dataKey="tips" fill={TIP_COLOR} radius={[3, 3, 0, 0]} isAnimationActive={false} />
          </BarChart>
        </ResponsiveContainer>
      </TimeZoomSurface>
    </ChartFrame>
  );
});

/** The leaders by tips over a window, each as a share of what the whole window paid. `price` adds a dollar column. */
export function TopContracts({ contracts, total, explorerUrl, price = null }: { contracts: ContractActivity[]; total: ActivityWindow; explorerUrl?: string; price?: number | null }) {
  if (contracts.length === 0) return null;
  return (
    <table className="mt-4 w-full text-xs sm:text-sm">
      <caption className="pb-1 text-left text-xs text-ink-3">Where the tips went</caption>
      <thead className="text-left text-xs text-ink-3">
        <tr>
          <th className="pb-1 font-normal">Contract called</th>
          <th className="pb-1 pl-3 text-right font-normal">Tipped</th>
          <th className="pb-1 pl-3 text-right font-normal">Tips, ETH</th>
          {price === null ? null : <th className="pb-1 pl-3 text-right font-normal">Tips, USD</th>}
          <th className="pb-1 pl-3 text-right font-normal">Share</th>
        </tr>
      </thead>
      <tbody>
        {contracts.map((c) => (
          <tr key={c.address ?? "create"} className="whitespace-nowrap border-t border-hairline">
            <td className="num py-1">
              {c.address === null ? (
                <span className="text-ink-2">contract creations</span>
              ) : explorerUrl ? (
                <a className="text-accent underline-offset-2 hover:underline" href={`${explorerUrl}/address/${c.address}`} target="_blank" rel="noreferrer">
                  {shortAddress(c.address)}
                </a>
              ) : (
                shortAddress(c.address)
              )}
            </td>
            <td className="num py-1 pl-3 text-right text-ink-2">
              {formatInteger(c.tipped)} of {formatInteger(c.txs)}
            </td>
            <td className="num py-1 pl-3 text-right text-ink">{formatEth(c.tipsWei, { unit: false })}</td>
            {price === null ? null : <td className="num py-1 pl-3 text-right text-ink-2">{formatUsd(weiToEthNumber(c.tipsWei) * price)}</td>}
            <td className="num py-1 pl-3 text-right text-ink-2">{shareOf(c.tipsWei, total.tipsWei)}</td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

/** Ticket sales over the page's range: what the card quotes in place of the fixed 24 h, labelled with the range the figures are for. */
export type FeedRangeTotals = { phrase: string; revenue: string; tickets: number };

/**
 * The sequencer feed's ticket round. Its own component, because the countdown ticks every second. With
 * `inRange` the revenue follows the page's range; without it, an api with no ticket history, the last 24 h.
 */
export function FastFeedCard({ feed, explorerUrl, inRange, quote }: { feed: FastFeed; explorerUrl?: string; inRange?: FeedRangeTotals | null; quote?: { ethUsd: EthUsd | null; nowMs: number } }) {
  const left = roundCountdown(feed.roundEndAt, useTicker(1000));
  // Panel edges by grid column: two columns, then three from sm, so a note opens into the card.
  const usd = (raw: string, align: NoteAlign, alignSm: NoteAlign) =>
    quote && isEthPriced(feed.token) ? <Usd eth={tokenAmountNumber(raw, feed.decimals)} ethUsd={quote.ethUsd} nowMs={quote.nowMs} formatEth={(v) => formatSignificant(v, 4)} unit={feed.token} align={align} alignSm={alignSm} /> : null;
  const withTickets = (raw: string, tickets: number, align: NoteAlign, alignSm: NoteAlign) => (
    <>
      {usd(raw, align, alignSm)}
      {formatInteger(tickets)} tickets
    </>
  );
  return (
    <Card>
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <Label>
          <Term lines={["paid access to the sequencer's transaction feed", "tickets are sold on chain in rounds, at a price that moves from round to round"]}>Fast Feed tickets</Term>
        </Label>
        <span className="num text-xs text-ink-2">{left === null ? "round over, reading the next" : `round ${formatInteger(feed.round)} ends in ${left}`}</span>
      </div>
      <div className="mt-3 grid grid-cols-2 gap-4 sm:grid-cols-3 lg:grid-cols-5">
        <Stat label="Ticket price" size="sm" value={formatTokenAmount(feed.price, feed.decimals)} unit={feed.token} hint={usd(feed.price, "start", "start")} />
        <Stat label="Sold this round" size="sm" value={formatInteger(feed.roundSold)} hint={`target ${formatInteger(feed.roundTarget)}, at most ${formatInteger(feed.roundMax)}`} />
        {feed.totals ? (
          <>
            {inRange ? (
              <Stat label={`Revenue, ${inRange.phrase}`} size="sm" value={formatTokenAmount(inRange.revenue, feed.decimals)} unit={feed.token} hint={withTickets(inRange.revenue, inRange.tickets, "start", "end")} />
            ) : (
              <Stat label="Revenue, last 24 h" size="sm" value={formatTokenAmount(feed.totals.dayRevenue, feed.decimals)} unit={feed.token} hint={usd(feed.totals.dayRevenue, "start", "end")} />
            )}
            <Stat label="Revenue, all time" size="sm" value={formatTokenAmount(feed.totals.revenue, feed.decimals)} unit={feed.token} hint={withTickets(feed.totals.revenue, feed.totals.tickets, "end", "start")} />
            <Stat label="Buyers, all time" size="sm" value={formatInteger(feed.totals.buyers)} />
          </>
        ) : null}
      </div>
      {explorerUrl ? (
        <a className="mt-3 inline-block text-xs text-accent underline-offset-2 hover:underline" href={`${explorerUrl}/address/${feed.contract}`} target="_blank" rel="noreferrer">
          Ticket contract
        </a>
      ) : null}
    </Card>
  );
}

/**
 * The priority gas auction as it happens. Every figure comes from the live snapshot and the block ring, so
 * it moves with the feed. The hour behind it is the history section's, at the page's range, so it is not
 * repeated here. Draws nothing for an api that does not serve activity yet.
 */
export function PriorityFees({ snapshot, blocks }: { snapshot: LiveSnapshot | null; blocks: BlockPoint[] }) {
  const bars = useMemo(() => tipBars(blocks), [blocks]);
  const activity = snapshot?.activity;
  if (!snapshot || !activity) return null;
  const { minute } = activity;
  const nowMs = Date.parse(snapshot.sampledAt);
  const price = freshUsdPrice(snapshot.ethUsd, nowMs);
  const off = activity.collectTips === false;
  return (
    <Section id="tips" title="Priority fees, live">
      {off ? (
        <p className="mb-4 max-w-[65ch] text-sm text-ink-2">This chain does not collect tips now, so bidding above the base fee changes nothing.</p>
      ) : (
        <div className="grid gap-4 lg:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]">
          <BidLadder minute={minute} baseFee={snapshot.baseFee} />
          <Card>
            <div className="mb-3 grid grid-cols-2 gap-4 sm:grid-cols-3">
              <Stat label="Tipping, last 60 s" size="sm" value={minute ? shareOf(minute.tipped, minute.txs) : "n/a"} hint={minute ? `${formatInteger(minute.tipped)} of ${formatInteger(minute.txs)} transactions` : undefined} />
              <Stat label="Tips, last 60 s" size="sm" value={minute ? formatEth(minute.tipsWei, { unit: false }) : "n/a"} unit={minute ? "ETH" : undefined} hint={minute ? <Usd eth={weiToEthNumber(minute.tipsWei)} ethUsd={snapshot.ethUsd} nowMs={nowMs} formatEth={() => formatEth(minute.tipsWei, { unit: false })} align="end" alignSm="start" /> : undefined} />
              <Stat label="Share of all fees" size="sm" value={minute ? shareOf(minute.tipsWei, minute.feesWei) : "n/a"} />
            </div>
            <p className="text-xs text-ink-3">Tips paid, millionths of an ETH per {TIP_BAR_S} s</p>
            <RangeSelection domain={bars.length > 0 ? BAR_DOMAIN : null} now={tipBarsEnd(blocks)}>
              <TipChart bars={bars} price={price} />
            </RangeSelection>
          </Card>
        </div>
      )}
    </Section>
  );
}
