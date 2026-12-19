"use client";

import { memo, useMemo, useState } from "react";
import { Area, CartesianGrid, ComposedChart, Line, ResponsiveContainer, Tooltip, XAxis, YAxis } from "recharts";
import { useActivity } from "@/hooks/useActivity";
import { ACTIVITY_RANGES } from "@/lib/api/activity";
import { formatTipPrice, formatTokenAmount, shareOf } from "@/lib/pga";
import { coverageNote, feedRows, feedTotals, hasTipPrices, timeTicks, tipRows, type FeedRow, type TipRow } from "@/lib/pgaHistory";
import type { ActivityRange, ActivitySeries, EthUsd, TicketSeries } from "@/types";
import { formatDateTime, formatEth, formatInteger, formatSignificant, formatTick } from "@/utils/format";
import { ChartTooltip, type TooltipRow } from "./ChartTooltip";
import { Card, ChartFrame, Label, Legend, Section, Stat, TIME_AXIS_RIGHT } from "./primitives";
import { TopContracts, Usd } from "./PriorityFees";
import { RangeTabs, type RangeOption } from "./RangeTabs";

const TIPS_COLOR = "var(--series-1)";
const P50_COLOR = "var(--series-2)";
const P90_COLOR = "var(--series-3)";
const TICKETS_COLOR = "var(--series-4)";
const PRICE_COLOR = "var(--series-2)";
const CHART_HEIGHT = 200;

const RANGE_OPTIONS: readonly RangeOption<ActivityRange>[] = ACTIVITY_RANGES.map((value) => ({ value, label: value }));

const stepTitle = (t: number) => formatDateTime(t);
const weiText = (v: unknown) => (typeof v === "string" ? formatTipPrice(v) : "n/a");
const eth = (v: unknown) => (typeof v === "number" ? `${formatSignificant(v, 3)} ETH` : "n/a");

/** An axis value in gwei back to wei for formatTipPrice. Recharts can hand a log axis anything. */
export function gweiTick(v: number): string {
  if (!Number.isFinite(v) || v <= 0) return "";
  return formatTipPrice(BigInt(Math.round(v * 1e9)).toString());
}

const TIP_ROWS: TooltipRow[] = [
  { label: "tips paid", color: TIPS_COLOR, kind: "rect", value: (r) => eth(r.tips) },
  { label: "median tip", color: P50_COLOR, value: (r) => weiText(r.p50Wei) },
  { label: "90th percentile tip", color: P90_COLOR, value: (r) => weiText(r.p90Wei) },
  { label: "transactions tipped", value: (r) => (typeof r.tippedTxs === "number" ? `${formatInteger(r.tippedTxs)} of ${formatInteger(Number(r.txs))}` : "not aggregated") },
];

function timeAxis(series: ActivitySeries) {
  const span = series.end - series.start;
  return <XAxis dataKey="t" type="number" domain={[series.start, series.end]} ticks={timeTicks(series.start, series.end)} interval={0} tickFormatter={(t: number) => formatTick(t, span)} tickLine axisLine={false} height={18} />;
}

const TipsChart = memo(function TipsChart({ series, rows }: { series: ActivitySeries; rows: TipRow[] }) {
  return (
    <ChartFrame height={CHART_HEIGHT} minWidth={320} label={`Tips paid per ${formatStep(series.step)} over the last ${series.range}`}>
      <ResponsiveContainer width="100%" height="100%">
        <ComposedChart data={rows} margin={{ top: 8, right: TIME_AXIS_RIGHT, bottom: 2, left: 0 }}>
          <CartesianGrid vertical={false} />
          {timeAxis(series)}
          <YAxis tickFormatter={(v: number) => formatSignificant(v, 2)} tickLine={false} axisLine={false} width={52} />
          <Tooltip isAnimationActive={false} content={(props) => <ChartTooltip {...props} title={stepTitle} rows={TIP_ROWS} />} />
          <Area dataKey="tips" type="stepAfter" stroke={TIPS_COLOR} fill={TIPS_COLOR} fillOpacity={0.25} connectNulls={false} isAnimationActive={false} />
        </ComposedChart>
      </ResponsiveContainer>
    </ChartFrame>
  );
});

const TipPriceChart = memo(function TipPriceChart({ series, rows }: { series: ActivitySeries; rows: TipRow[] }) {
  return (
    <ChartFrame height={CHART_HEIGHT} minWidth={320} label={`Median and 90th percentile tip per unit of gas over the last ${series.range}`}>
      <ResponsiveContainer width="100%" height="100%">
        <ComposedChart data={rows} margin={{ top: 8, right: TIME_AXIS_RIGHT, bottom: 2, left: 0 }}>
          <CartesianGrid vertical={false} />
          {timeAxis(series)}
          <YAxis scale="log" domain={["auto", "auto"]} allowDataOverflow tickFormatter={gweiTick} tickLine={false} axisLine={false} width={72} />
          <Tooltip isAnimationActive={false} content={(props) => <ChartTooltip {...props} title={stepTitle} rows={TIP_ROWS} />} />
          <Line dataKey="p90" stroke={P90_COLOR} dot={false} connectNulls={false} isAnimationActive={false} />
          <Line dataKey="p50" stroke={P50_COLOR} dot={false} connectNulls={false} isAnimationActive={false} />
        </ComposedChart>
      </ResponsiveContainer>
    </ChartFrame>
  );
});

function feedTooltip(feed: TicketSeries): TooltipRow[] {
  return [
    { label: "tickets sold", color: TICKETS_COLOR, kind: "rect", value: (r) => formatInteger(Number(r.tickets)) },
    { label: `highest price, ${feed.token}`, color: PRICE_COLOR, value: (r) => (typeof r.priceMax === "number" ? formatSignificant(r.priceMax, 4) : "no sale") },
    { label: `lowest price, ${feed.token}`, value: (r) => (typeof r.priceMin === "number" ? formatSignificant(r.priceMin, 4) : "no sale") },
    { label: "buyers", value: (r) => formatInteger(Number(r.buyers)) },
  ];
}

const FeedChart = memo(function FeedChart({ series, feed, rows }: { series: ActivitySeries; feed: TicketSeries; rows: FeedRow[] }) {
  const tooltip = useMemo(() => feedTooltip(feed), [feed]);
  return (
    <ChartFrame height={CHART_HEIGHT} minWidth={320} label={`Fast Feed tickets sold and ticket price over the last ${series.range}`}>
      <ResponsiveContainer width="100%" height="100%">
        <ComposedChart data={rows} margin={{ top: 8, right: TIME_AXIS_RIGHT, bottom: 2, left: 0 }}>
          <CartesianGrid vertical={false} />
          {timeAxis(series)}
          <YAxis yAxisId="tickets" allowDecimals={false} tickLine={false} axisLine={false} width={40} />
          <YAxis yAxisId="price" orientation="right" tickFormatter={(v: number) => formatSignificant(v, 3)} tickLine={false} axisLine={false} width={56} />
          <Tooltip isAnimationActive={false} content={(props) => <ChartTooltip {...props} title={stepTitle} rows={tooltip} />} />
          <Area yAxisId="tickets" dataKey="tickets" type="stepAfter" stroke={TICKETS_COLOR} fill={TICKETS_COLOR} fillOpacity={0.25} isAnimationActive={false} />
          <Line yAxisId="price" dataKey="priceMax" stroke={PRICE_COLOR} dot={feed.points.length < 40} connectNulls isAnimationActive={false} />
        </ComposedChart>
      </ResponsiveContainer>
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
          <Stat label="Tips paid" size="sm" value={formatEth(total.tipsWei, { unit: false })} unit="ETH" hint={<Usd wei={total.tipsWei} ethUsd={ethUsd} nowMs={nowMs} />} />
          <Stat label="Tipping" size="sm" value={shareOf(total.tipped, total.txs)} hint="of all transactions" />
          <Stat label="Tips on swaps" size="sm" value={shareOf(total.swapTipsWei, total.tipsWei)} hint="of all tips paid" />
          <Stat label="Tips wasted" size="sm" value={shareOf(total.failedTipsWei, total.tipsWei)} hint={`on ${formatInteger(total.tippedFailed)} failed transactions`} />
        </>
      ) : null}
    </div>
  );
}

function FeedCard({ series, feed }: { series: ActivitySeries; feed: TicketSeries }) {
  const rows = useMemo(() => feedRows(feed, series.start, series.end, series.step), [feed, series.start, series.end, series.step]);
  const totals = useMemo(() => feedTotals(feed), [feed]);
  return (
    <Card className="mt-4">
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <Label>Fast Feed tickets, last {series.range}</Label>
        <span className="num text-xs text-ink-2">
          {formatInteger(totals.tickets)} tickets, {formatTokenAmount(totals.revenue, feed.decimals)} {feed.token}
        </span>
      </div>
      {feed.points.length === 0 ? (
        <p className="mt-3 text-sm text-ink-2">No tickets were sold in this range.</p>
      ) : (
        <div className="mt-3 space-y-2">
          <Legend items={[{ label: "tickets sold, left axis", color: TICKETS_COLOR, kind: "rect" }, { label: `highest ticket price, ${feed.token}, right axis`, color: PRICE_COLOR }]} />
          <FeedChart series={series} feed={feed} rows={rows} />
        </div>
      )}
    </Card>
  );
}

/**
 * What the priority gas auction did over a range: tips, what was bid, who received them and the Fast
 * Feed tickets sold beside it. Draws nothing for an api that does not serve the history yet.
 */
export function PgaHistory({ network, collectTips, ethUsd, nowMs, explorerUrl }: { network: string | null; collectTips: boolean | null; ethUsd: EthUsd | null; nowMs: number; explorerUrl?: string }) {
  const [range, setRange] = useState<ActivityRange>("24h");
  const state = useActivity(network, range);
  // The last range that loaded stays up while another loads or fails, so the tabs to switch back stay
  // with it. Only a network that has never answered draws nothing, which is how an older api reads.
  const [kept, setKept] = useState<{ network: string | null; series: ActivitySeries } | null>(null);
  if (state.data !== null && (kept?.series !== state.data || kept.network !== network)) setKept({ network, series: state.data });
  const series = state.data ?? (kept?.network === network ? kept.series : null);
  const rows = useMemo(() => (series ? tipRows(series) : []), [series]);
  if (series === null) return null;
  const tips = collectTips !== false;
  const note = coverageNote(series);
  return (
    <Section id="tips-history" title="Priority fees, history" aside={<RangeTabs options={RANGE_OPTIONS} value={range} onChange={setRange} label="Tip history range" loading={state.loading} />}>
      {state.error ? <p className="mb-3 text-sm text-critical">Could not load tip history: {state.error}</p> : null}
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
                  <TipsChart series={series} rows={rows} />
                </div>
              </Card>
              <Card>
                <Label>Tip per unit of gas, median and 90th percentile</Label>
                {hasTipPrices(rows) ? (
                  <div className="mt-3 space-y-2">
                    <Legend items={PRICE_LEGEND} />
                    <TipPriceChart series={series} rows={rows} />
                  </div>
                ) : (
                  <p className="mt-3 text-sm text-ink-2">No tip prices to show: nobody tipped in a known step of this range.</p>
                )}
              </Card>
            </div>
          ) : null}
          {tips && series.total ? (
            <Card className="mt-4">
              <TopContracts contracts={series.topContracts} total={series.total} explorerUrl={explorerUrl} />
              {series.topContracts.length === 0 ? <p className="text-sm text-ink-2">Nobody tipped in this range.</p> : null}
            </Card>
          ) : null}
        </>
      )}
      {series.fastFeed ? <FeedCard series={series} feed={series.fastFeed} /> : null}
    </Section>
  );
}

/** A step as a reader says it: "15 min", "6 h", "day". */
export function formatStep(seconds: number): string {
  if (seconds >= 86_400) return seconds === 86_400 ? "day" : `${formatSignificant(seconds / 86_400, 2)} days`;
  if (seconds >= 3_600) return seconds === 3_600 ? "hour" : `${formatSignificant(seconds / 3_600, 2)} h`;
  return seconds === 60 ? "minute" : `${formatSignificant(seconds / 60, 2)} min`;
}

