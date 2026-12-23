"use client";

import { memo, useMemo, useState, type ReactNode } from "react";
import { Area, CartesianGrid, ComposedChart, Line, ResponsiveContainer, Tooltip, XAxis, YAxis } from "recharts";
import { useActivity } from "@/hooks/useActivity";
import { formatTipPrice, formatTokenAmount, shareOf, tokenAmountNumber } from "@/lib/pga";
import { coverageNote, feedRows, feedTotals, hasTipPrices, timeTicks, tipRows, type FeedRow, type TipRow } from "@/lib/pgaHistory";
import { windowLabel } from "@/lib/timeWindow";
import type { ActivityRange, ActivitySeries, EthUsd, NamedRange, TicketSeries } from "@/types";
import { formatDateTime, formatEth, formatInteger, formatSignificant, formatTick, formatUsd, freshUsdPrice, isEthPriced, weiToEthNumber, withUsd } from "@/utils/format";
import { ChartTooltip, type TooltipRow } from "./ChartTooltip";
import { Card, ChartFrame, Label, Legend, Section, Stat, TIME_AXIS_RIGHT } from "./primitives";
import { BidLadder, TopContracts } from "./PriorityFees";
import { RangeSelection, TimeZoomControls, TimeZoomSurface, useTimeZoomChart, type TimeDomain } from "./TimeZoom";
import { Usd } from "./Usd";

const TIPS_COLOR = "var(--series-1)";
const P50_COLOR = "var(--series-2)";
const P90_COLOR = "var(--series-3)";
const TICKETS_COLOR = "var(--series-4)";
const PRICE_COLOR = "var(--series-2)";
const CHART_HEIGHT = 200;

const stepTitle = (t: number) => formatDateTime(t);
const weiText = (v: unknown) => (typeof v === "string" ? formatTipPrice(v) : "n/a");

/** An axis value in gwei back to wei for formatTipPrice. Recharts can hand a log axis anything. */
export function gweiTick(v: number): string {
  if (!Number.isFinite(v) || v <= 0) return "";
  return formatTipPrice(BigInt(Math.round(v * 1e9)).toString());
}

/** `price` is dollars per ETH, or null to leave the tips in ETH alone. */
function tipTooltip(price: number | null): TooltipRow[] {
  return [
    { label: "tips paid", color: TIPS_COLOR, kind: "rect", value: (r) => (typeof r.tips === "number" ? withUsd(`${formatSignificant(r.tips, 3)} ETH`, r.tips, price) : "n/a") },
    { label: "median tip", color: P50_COLOR, value: (r) => weiText(r.p50Wei) },
    { label: "90th percentile tip", color: P90_COLOR, value: (r) => weiText(r.p90Wei) },
    { label: "transactions tipped", value: (r) => (typeof r.tippedTxs === "number" ? `${formatInteger(r.tippedTxs)} of ${formatInteger(Number(r.txs))}` : "not aggregated") },
  ];
}

function timeAxis(series: ActivitySeries) {
  const span = series.end - series.start;
  return <XAxis dataKey="t" type="number" domain={[series.start, series.end]} ticks={timeTicks(series.start, series.end)} interval={0} tickFormatter={(t: number) => formatTick(t, span)} tickLine axisLine={false} height={18} />;
}

const TipsChart = memo(function TipsChart({ series, rows, price }: { series: ActivitySeries; rows: TipRow[]; price: number | null }) {
  const tooltip = useMemo(() => tipTooltip(price), [price]);
  const zoom = useTimeZoomChart();
  return (
    <ChartFrame height={CHART_HEIGHT} minWidth={320} label={`Tips paid per ${formatStep(series.step)}, ${seriesPhrase(series)}`}>
      <TimeZoomSurface zoom={zoom}>
        <ResponsiveContainer width="100%" height="100%">
          <ComposedChart data={rows} margin={{ top: 8, right: TIME_AXIS_RIGHT, bottom: 2, left: 0 }}>
            <CartesianGrid vertical={false} />
            {timeAxis(series)}
            <YAxis tickFormatter={(v: number) => formatSignificant(v, 2)} tickLine={false} axisLine={false} width={52} />
            <Tooltip isAnimationActive={false} content={(props) => <ChartTooltip {...props} title={stepTitle} rows={tooltip} />} />
            <Area dataKey="tips" type="stepAfter" stroke={TIPS_COLOR} fill={TIPS_COLOR} fillOpacity={0.25} dot={rows.length < 3} connectNulls={false} isAnimationActive={false} />
          </ComposedChart>
        </ResponsiveContainer>
      </TimeZoomSurface>
    </ChartFrame>
  );
});

const TipPriceChart = memo(function TipPriceChart({ series, rows, price }: { series: ActivitySeries; rows: TipRow[]; price: number | null }) {
  const tooltip = useMemo(() => tipTooltip(price), [price]);
  const zoom = useTimeZoomChart();
  return (
    <ChartFrame height={CHART_HEIGHT} minWidth={320} label={`Median and 90th percentile tip per unit of gas, ${seriesPhrase(series)}`}>
      <TimeZoomSurface zoom={zoom}>
        <ResponsiveContainer width="100%" height="100%">
          <ComposedChart data={rows} margin={{ top: 8, right: TIME_AXIS_RIGHT, bottom: 2, left: 0 }}>
            <CartesianGrid vertical={false} />
            {timeAxis(series)}
            <YAxis scale="log" domain={["auto", "auto"]} allowDataOverflow tickFormatter={gweiTick} tickLine={false} axisLine={false} width={72} />
            <Tooltip isAnimationActive={false} content={(props) => <ChartTooltip {...props} title={stepTitle} rows={tooltip} />} />
            <Line dataKey="p90" stroke={P90_COLOR} dot={rows.length < 3} connectNulls={false} isAnimationActive={false} />
            <Line dataKey="p50" stroke={P50_COLOR} dot={rows.length < 3} connectNulls={false} isAnimationActive={false} />
          </ComposedChart>
        </ResponsiveContainer>
      </TimeZoomSurface>
    </ChartFrame>
  );
});

/** `price` is dollars per ETH; it prices the tickets only when they are sold in ETH or WETH. */
function feedTooltip(feed: TicketSeries, price: number | null): TooltipRow[] {
  const usd = isEthPriced(feed.token) ? price : null;
  return [
    { label: "tickets sold", color: TICKETS_COLOR, kind: "rect", value: (r) => formatInteger(Number(r.tickets)) },
    { label: `highest price, ${feed.token}`, color: PRICE_COLOR, value: (r) => (typeof r.priceMax === "number" ? withUsd(formatSignificant(r.priceMax, 4), r.priceMax, usd) : "no sale") },
    { label: `lowest price, ${feed.token}`, value: (r) => (typeof r.priceMin === "number" ? withUsd(formatSignificant(r.priceMin, 4), r.priceMin, usd) : "no sale") },
    { label: "buyers", value: (r) => formatInteger(Number(r.buyers)) },
  ];
}

const FeedChart = memo(function FeedChart({ series, feed, rows, price }: { series: ActivitySeries; feed: TicketSeries; rows: FeedRow[]; price: number | null }) {
  const tooltip = useMemo(() => feedTooltip(feed, price), [feed, price]);
  const zoom = useTimeZoomChart();
  return (
    <ChartFrame height={CHART_HEIGHT} minWidth={320} label={`Fast Feed tickets sold and ticket price, ${seriesPhrase(series)}`}>
      <TimeZoomSurface zoom={zoom}>
        <ResponsiveContainer width="100%" height="100%">
          <ComposedChart data={rows} margin={{ top: 8, right: TIME_AXIS_RIGHT, bottom: 2, left: 0 }}>
            <CartesianGrid vertical={false} />
            {timeAxis(series)}
            <YAxis yAxisId="tickets" allowDecimals={false} tickLine={false} axisLine={false} width={40} />
            <YAxis yAxisId="price" orientation="right" tickFormatter={(v: number) => formatSignificant(v, 3)} tickLine={false} axisLine={false} width={56} />
            <Tooltip isAnimationActive={false} content={(props) => <ChartTooltip {...props} title={stepTitle} rows={tooltip} />} />
            <Area yAxisId="tickets" dataKey="tickets" type="stepAfter" stroke={TICKETS_COLOR} fill={TICKETS_COLOR} fillOpacity={0.25} dot={rows.length < 3} isAnimationActive={false} />
            <Line yAxisId="price" dataKey="priceMax" stroke={PRICE_COLOR} dot={feed.points.length < 40} connectNulls isAnimationActive={false} />
          </ComposedChart>
        </ResponsiveContainer>
      </TimeZoomSurface>
    </ChartFrame>
  );
});

const PRICE_LEGEND = [
  { label: "median", color: P50_COLOR },
  { label: "90th percentile", color: P90_COLOR },
];

function Totals({ series, ethUsd, nowMs, tips }: { series: ActivitySeries; ethUsd: EthUsd | null; nowMs: number; tips: boolean }) {
  const total = series.total;
  if (total === null) return null;
  return (
    <div className="grid grid-cols-2 gap-4 sm:grid-cols-3 lg:grid-cols-6">
      <Stat label="Transactions" size="sm" value={formatInteger(total.txs)} hint={`${shareOf(total.failed, total.txs)} failed`} />
      <Stat label="Wallets" size="sm" value={formatInteger(total.senders)} hint={tips ? `${formatInteger(total.tippers)} tipped` : undefined} />
      {tips ? (
        <>
          <Stat label="Tips paid" size="sm" value={formatEth(total.tipsWei, { unit: false })} unit="ETH" hint={<Usd eth={weiToEthNumber(total.tipsWei)} ethUsd={ethUsd} nowMs={nowMs} formatEth={() => formatEth(total.tipsWei, { unit: false })} alignSm="end" />} />
          <Stat label="Tipping" size="sm" value={shareOf(total.tipped, total.txs)} hint="of all transactions" />
          <Stat label="Tips on swaps" size="sm" value={shareOf(total.swapTipsWei, total.tipsWei)} hint="of all tips paid" />
          <Stat label="Tips wasted" size="sm" value={shareOf(total.failedTipsWei, total.tipsWei)} hint={`on ${formatInteger(total.tippedFailed)} failed transactions`} />
        </>
      ) : null}
    </div>
  );
}

/** `price` is dollars per ETH, or null for no fresh quote. */
export function FeedCard({ series, feed, price = null }: { series: ActivitySeries; feed: TicketSeries; price?: number | null }) {
  const rows = useMemo(() => feedRows(feed, series.start, series.end, series.step), [feed, series.start, series.end, series.step]);
  const totals = useMemo(() => feedTotals(feed), [feed]);
  const revenueUsd = isEthPriced(feed.token) && price !== null ? ` (${formatUsd(tokenAmountNumber(totals.revenue, feed.decimals) * price)})` : "";
  return (
    <Card className="mt-4">
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <Label>Fast Feed tickets, {seriesPhrase(series)}</Label>
        <span className="num text-xs text-ink-2">
          {formatInteger(totals.tickets)} tickets, {formatTokenAmount(totals.revenue, feed.decimals)} {feed.token}
          {revenueUsd}
        </span>
      </div>
      {feed.points.length === 0 ? (
        <p className="mt-3 text-sm text-ink-2">No tickets were sold in this range.</p>
      ) : (
        <div className="mt-3 space-y-2">
          <Legend items={[{ label: "tickets sold, left axis", color: TICKETS_COLOR, kind: "rect" }, { label: `highest ticket price, ${feed.token}, right axis`, color: PRICE_COLOR }]} />
          <FeedChart series={series} feed={feed} rows={rows} price={price} />
        </div>
      )}
    </Card>
  );
}

/** Makes the charts of an activity series select the page's range, over the span that series covers. */
export function ActivitySelection({ series, children }: { series: ActivitySeries; children: ReactNode }) {
  const domain = useMemo<TimeDomain>(() => [series.start, series.end], [series.start, series.end]);
  return (
    <RangeSelection domain={domain} resolution={series.resolution}>
      {children}
    </RangeSelection>
  );
}

/**
 * The activity history of a range, keeping the last range that loaded on screen while another loads or
 * fails, so the page does not collapse under the reader. Only a network that has never answered reads as
 * null, which is how an older api without the endpoint reads.
 */
export function useKeptActivity(network: string | null, range: ActivityRange): { series: ActivitySeries | null; loading: boolean; error: string | null } {
  const state = useActivity(network, range);
  const [kept, setKept] = useState<{ network: string | null; series: ActivitySeries } | null>(null);
  if (state.data !== null && (kept?.series !== state.data || kept.network !== network)) setKept({ network, series: state.data });
  return { series: state.data ?? (kept?.network === network ? kept.series : null), loading: state.loading, error: state.error };
}

/**
 * What the priority gas auction did over the page's range: tips, what was bid and who received them.
 * Draws nothing for an api that does not serve the history yet.
 */
export function PgaHistory({
  network,
  range,
  collectTips,
  ethUsd,
  nowMs,
  explorerUrl,
  baseFee = null,
}: {
  network: string | null;
  range: ActivityRange;
  collectTips: boolean | null;
  ethUsd: EthUsd | null;
  nowMs: number;
  explorerUrl?: string;
  /** The base fee now, which the range's bid ladder reads its tips against; null leaves that column out. */
  baseFee?: string | null;
}) {
  const { series, error } = useKeptActivity(network, range);
  const rows = useMemo(() => (series ? tipRows(series) : []), [series]);
  const price = freshUsdPrice(ethUsd, nowMs);
  if (series === null) return null;
  const tips = collectTips !== false;
  const note = coverageNote(series);
  return (
    // The range the data is for, which trails the requested one while that loads or after it fails.
    <Section id="tips-history" title={`Priority fees, ${seriesPhrase(series)}`}>
      {error ? <p className="mb-3 text-sm text-critical">Could not load tip history: {error}</p> : null}
      <ActivitySelection series={series}>
        <TimeZoomControls className="mb-3" />
        {series.points.length === 0 ? (
          <p className="text-sm text-ink-2">No activity recorded in this range yet.</p>
        ) : (
          <>
            <Totals series={series} ethUsd={ethUsd} nowMs={nowMs} tips={tips} />
            {note ? <p className="mt-3 max-w-[65ch] text-xs text-ink-3">{note}</p> : null}
            {tips ? (
              <div className="mt-4 grid gap-4 lg:grid-cols-2">
                <Card>
                  <Label>Tips paid, ETH per {formatStep(series.step)}</Label>
                  <div className="mt-3">
                    <TipsChart series={series} rows={rows} price={price} />
                  </div>
                </Card>
                <Card>
                  <Label>Tip per unit of gas, median and 90th percentile</Label>
                  {hasTipPrices(rows) ? (
                    <div className="mt-3 space-y-2">
                      <Legend items={PRICE_LEGEND} />
                      <TipPriceChart series={series} rows={rows} price={price} />
                    </div>
                  ) : (
                    <p className="mt-3 text-sm text-ink-2">No tip prices to show: nobody tipped in a known step of this range.</p>
                  )}
                </Card>
              </div>
            ) : null}
            {tips && series.total ? (
              <div className="mt-4 grid gap-4 lg:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]">
                <BidLadder minute={series.total} baseFee={baseFee} window={seriesPhrase(series)} />
                <Card>
                  <TopContracts contracts={series.topContracts} total={series.total} explorerUrl={explorerUrl} price={price} />
                  {series.topContracts.length === 0 ? <p className="text-sm text-ink-2">Nobody tipped in this range.</p> : null}
                </Card>
              </div>
            ) : null}
          </>
        )}
      </ActivitySelection>
    </Section>
  );
}

const RANGE_PHRASES: Record<NamedRange, string> = { "1h": "last hour", "24h": "last 24 hours", "7d": "last 7 days", "30d": "last 30 days", "90d": "last 90 days", all: "all indexed history" };

/** A range as a heading says it: "last 7 days", "all indexed history". */
export function rangePhrase(range: NamedRange): string {
  return RANGE_PHRASES[range];
}

/** The span a loaded series covers as a heading says it. A selection is named by the steps that answered
 * it, which are whole and so can reach a little past what was dragged. */
export function seriesPhrase(series: Pick<ActivitySeries, "range" | "start" | "end">): string {
  return series.range === "custom" ? windowLabel({ from: series.start, to: series.end }) : rangePhrase(series.range);
}

/** A step as a reader says it: "15 min", "6 h", "day". */
export function formatStep(seconds: number): string {
  if (seconds >= 86_400) return seconds === 86_400 ? "day" : `${formatSignificant(seconds / 86_400, 2)} days`;
  if (seconds >= 3_600) return seconds === 3_600 ? "hour" : `${formatSignificant(seconds / 3_600, 2)} h`;
  return seconds === 60 ? "minute" : `${formatSignificant(seconds / 60, 2)} min`;
}

