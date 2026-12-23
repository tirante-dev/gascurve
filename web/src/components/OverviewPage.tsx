"use client";

import Link from "next/link";
import type { ReactNode } from "react";
import { useLiveFrame } from "@/hooks/useSmoothedLive";
import { useTicker } from "@/hooks/useTicker";
import { heroClock, heroSpan } from "@/lib/hero";
import { pageHref, searchWithRange } from "@/lib/pages";
import { isTimeWindow } from "@/lib/timeWindow";
import { formatTipPrice, formatTokenAmount, roundCountdown, shareOf, tokenAmountNumber } from "@/lib/pga";
import { targetValues } from "@/lib/smoothing";
import type { Activity, ActivityWindow, FastFeed, LiveSnapshot, OwnerAction } from "@/types";
import { FIXED_WIDTH_CH, formatDateTime, formatEth, formatGasPerSecond, formatGweiFixed, formatInteger, formatMultiplierFixed, formatGwei, freshUsdPrice, isEthPriced, weiToEthNumber, withUsd } from "@/utils/format";
import { FeeGauge, type GaugeTip } from "./FeeGauge";
import { HeroChartPanel, RESYNC_COPY, WAITING_COPY } from "./LiveHero";
import { PageLead, useNetworkShell, type NetworkShellValue } from "./NetworkShell";
import { Figure, Label, StatusPill } from "./primitives";
import { RangeSelection, TimeZoomControls, type TimeDomain } from "./TimeZoom";

const TIPPER_QUANTILES = [
  ["p25", 0.25],
  ["p50", 0.5],
  ["p75", 0.75],
  ["p90", 0.9],
  ["p99", 0.99],
] as const;

/**
 * The tip of the median transaction, tippers or not, from the tippers' quantiles: the non-tippers sit
 * at the bottom, so the median is the tippers' 1 - 0.5/share quantile, read at the nearest one served.
 * Null when half or more paid no tip at all.
 */
export function medianTransactionTip(window: ActivityWindow): string | null {
  if (window.tipPrice === null || window.txs <= 0) return null;
  const share = window.tipped / window.txs;
  if (share <= 0.5) return null;
  const q = 1 - 0.5 / share;
  const [key] = TIPPER_QUANTILES.reduce((best, cur) => (Math.abs(cur[1] - q) < Math.abs(best[1] - q) ? cur : best));
  return window.tipPrice[key];
}

/**
 * The tip the gauge adds to the base fee, from the last minute. Undefined for an api that serves no
 * activity at all, so the gauge reads the base fee alone, as it always did.
 */
export function gaugeTip(activity: Activity | null | undefined, floorWei?: string): GaugeTip | undefined {
  if (activity === undefined) return undefined;
  if (activity === null || activity.minute === null) return { medianWei: null, p90Wei: null, note: "Base fee only: collecting the first minute of tips.", floorWei };
  if (activity.collectTips === false) return { medianWei: null, p90Wei: null, note: "Base fee only: this chain does not collect tips now.", floorWei };
  const { minute } = activity;
  if (minute.tipPrice === null) return { medianWei: null, p90Wei: null, note: "Base fee only: nobody tipped in the last 60 s.", floorWei };
  const median = medianTransactionTip(minute);
  const note = median === null ? `Base fee only: ${shareOf(minute.tipped, minute.txs)} of transactions tipped, so the median one paid none.` : "";
  return { medianWei: median, p90Wei: minute.tipPrice.p90, note, floorWei };
}

/** A drill-down tile: the page it opens, the figure that summarises it and a line or two under that. */
/** Three significant digits under 1, four decimals over it: eight characters covers both up to 999. */
const TILE_AMOUNT_CH = 8;

/** `ch` reserves the figure's width, so the unit after it stays put as the value changes length. */
function Tile({ href, title, value, ch, unit, hints }: { href: string; title: string; value: ReactNode; ch?: number; unit?: string; hints: string[] }) {
  return (
    <Link href={href} className="vw-card group block p-4 transition-colors hover:border-accent focus-visible:border-accent">
      <div className="flex items-center justify-between">
        <Label>{title}</Label>
        <span className="text-sm text-ink-3 transition-transform group-hover:translate-x-0.5 group-hover:text-accent motion-reduce:transition-none" aria-hidden="true">
          →
        </span>
      </div>
      <div className="num mt-2 text-2xl leading-none text-ink">
        {ch ? <Figure ch={ch}>{value}</Figure> : value}
        {unit ? <span className="ml-1 text-sm font-normal text-ink-2">{unit}</span> : null}
      </div>
      {/* One line each, whatever the figures: a hint that wrapped as its value grew would move the row and the page under it. */}
      {hints.map((hint, i) => (
        <div key={i} className="mt-1.5 truncate text-xs text-ink-3" title={hint}>
          {hint}
        </div>
      ))}
    </Link>
  );
}

function FastFeedTile({ href, feed, price }: { href: string; feed: FastFeed; price: number | null }) {
  const left = roundCountdown(feed.roundEndAt, useTicker(1000));
  const perTicket = withUsd("Per ticket", tokenAmountNumber(feed.price, feed.decimals), isEthPriced(feed.token) ? price : null);
  return (
    <Tile
      href={href}
      title="Fast Feed"
      value={formatTokenAmount(feed.price, feed.decimals)}
      ch={TILE_AMOUNT_CH}
      unit={feed.token}
      hints={[`${perTicket}, round ${formatInteger(feed.round)}${left ? `, ${left} left` : ", closing"}`, `${formatInteger(feed.roundSold)} sold of ${formatInteger(feed.roundTarget)} targeted`]}
    />
  );
}

function LatestAction({ actions, href }: { actions: OwnerAction[] | null; href: string }) {
  // While the list loads its line is held open: the footer sits at the fold on a desktop, and a line
  // arriving above it would push it down.
  if (actions === null)
    return (
      <p className="mt-4 text-sm" aria-hidden="true">
        &nbsp;
      </p>
    );
  const action = actions[0];
  if (action === undefined) return null;
  return (
    <p className="mt-4 text-sm text-ink-2">
      Latest owner action: <code className="text-ink">{action.method}</code> at block <span className="num text-ink">{formatInteger(action.block)}</span>, {formatDateTime(action.at)}.{" "}
      <Link className="text-accent underline-offset-2 hover:underline" href={href}>
        All owner actions
      </Link>
    </p>
  );
}

/**
 * The overview: one figure for what gas costs now, base fee and going tip together, the base fee chart at
 * the shared range, and a tile per drill-down that moves with the feed.
 */
export function OverviewPage() {
  const { name, displayName, smooth, snapshot, status, range, series, model, actions } = useNetworkShell();
  const frame = useLiveFrame(smooth.frame);
  return (
    <>
      <PageLead title={`${displayName} gas pricing`}>What gas costs now, base fee and going tip together. Each tile opens its own page.</PageLead>
      <div className="relative isolate mt-4">
        <div className="vw-horizon" aria-hidden="true" />
        {snapshot === null ? (
          // As tall as the card, tiles and owner-action line that replace it (measured at lg and xl; below lg
          // they outgrow the screen), so the first sample fills the space rather than pushing the page down.
          <div className="vw-card min-h-svh p-5 text-sm text-ink-2 lg:min-h-[37.75rem] xl:min-h-[39rem]" aria-busy="true">
            <div className="flex items-center justify-between">
              <span>{smooth.resyncing ? RESYNC_COPY : WAITING_COPY}</span>
              <StatusPill status={status} announce={false} />
            </div>
          </div>
        ) : (
          <OverviewBody snapshot={snapshot} frame={frame} range={range} seriesState={series} model={model} name={name} actions={actions} />
        )}
      </div>
    </>
  );
}

function OverviewBody({
  snapshot,
  frame,
  range,
  seriesState,
  model,
  name,
  actions,
}: {
  snapshot: LiveSnapshot;
  frame: ReturnType<typeof useLiveFrame>;
  range: NetworkShellValue["range"];
  seriesState: NetworkShellValue["series"];
  model: NetworkShellValue["model"];
  name: string;
  actions: OwnerAction[] | null;
}) {
  const v = frame.values ?? targetValues(snapshot, frame.blocks, 0);
  const tip = gaugeTip(snapshot.activity, snapshot.minBaseFee);
  const minute = snapshot.activity?.minute ?? null;
  const tipsOff = snapshot.activity?.collectTips === false;
  // A tile is a link, so its dollars are plain text: a HoverNote's focusable figure cannot sit inside an anchor.
  const price = freshUsdPrice(snapshot.ethUsd, Date.parse(snapshot.sampledAt));
  const series = range === "live" ? null : seriesState.data;
  const zoomDomain: TimeDomain | null = range === "live" ? (frame.blocks.length >= 2 ? [-heroSpan(), 0] : null) : series && series.points.length > 0 ? [series.from, series.to] : null;
  // A selection goes with the link, so a tile opened in a new tab shows the same span.
  const search = isTimeWindow(range) ? searchWithRange("", range) : "";
  return (
    <>
      <div className="vw-card vw-lit p-5">
        <div className="grid grid-cols-1 gap-6 lg:grid-cols-12">
          <div className="flex flex-col justify-center gap-4 lg:col-span-4">
            <FeeGauge baseFeeGwei={v.baseFeeGwei} floorGwei={formatGwei(snapshot.minBaseFee)} multiplier={v.multiplier} exponent={v.exponent} tip={tip} />
          </div>
          <div className="flex min-w-0 flex-col gap-3 lg:col-span-8">
            <RangeSelection domain={zoomDomain} now={range === "live" ? heroClock(frame.blocks, frame.places, frame.nowMs) : undefined} resolution={series?.resolution}>
              <TimeZoomControls />
              <HeroChartPanel
                snapshot={snapshot}
                blocks={frame.blocks}
                places={frame.places}
                nowMs={frame.nowMs}
                range={range}
                series={series}
                seriesLoading={seriesState.loading}
                seriesError={seriesState.error}
                model={model}
              />
            </RangeSelection>
            {/* Under the chart, not the gauge: beside a chart of fixed height the gauge column sets the card's height. */}
            {tip !== undefined && !tipsOff ? (
              <dl className="mt-auto grid grid-cols-2 gap-x-4 gap-y-3 border-t border-hairline pt-3 text-sm">
                <div>
                  <dt className="text-xs text-ink-3">Tipping, last 60 s</dt>
                  <dd className="num text-ink">{minute ? shareOf(minute.tipped, minute.txs) : "n/a"}</dd>
                </div>
                <div>
                  <dt className="text-xs text-ink-3">Tip to outbid 90% of tippers</dt>
                  <dd className="num text-ink">{tip.p90Wei === null ? "n/a" : formatTipPrice(tip.p90Wei)}</dd>
                </div>
              </dl>
            ) : null}
          </div>
        </div>
      </div>

      <div className="mt-4 grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
        <Tile
          href={pageHref(name, "base-fee", undefined, search)}
          title="Base fee"
          value={formatGweiFixed(v.baseFeeGwei)}
          ch={FIXED_WIDTH_CH.gwei}
          unit="gwei"
          hints={[`${formatMultiplierFixed(v.multiplier)}× the floor, x ${v.exponent.toFixed(4)}`, v.gasPerSecond60 === null ? "Load, 60 s: n/a" : `Load, 60 s: ${formatGasPerSecond(v.gasPerSecond60)}`]}
        />
        {tipsOff ? (
          <Tile href={pageHref(name, "priority-fees", undefined, search)} title="Priority fees" value="Off" hints={["This chain does not collect tips now"]} />
        ) : (
          <Tile
            href={pageHref(name, "priority-fees", undefined, search)}
            title="Priority fees"
            value={minute ? formatEth(minute.tipsWei, { unit: false }) : "n/a"}
            ch={minute ? TILE_AMOUNT_CH : undefined}
            unit={minute ? "ETH" : undefined}
            hints={[minute ? withUsd("Tips, last 60 s", weiToEthNumber(minute.tipsWei), price) : "Tips, last 60 s", minute ? `${shareOf(minute.tipped, minute.txs)} tipping, ${shareOf(minute.tipsWei, minute.feesWei)} of fees` : "Collecting the first minute"]}
          />
        )}
        {snapshot.fastFeed ? <FastFeedTile href={pageHref(name, "fast-feed", undefined, search)} feed={snapshot.fastFeed} price={price} /> : null}
        <Tile
          href={pageHref(name, "fees", undefined, search)}
          title="Fee flows"
          value={minute ? formatEth(minute.feesWei, { unit: false }) : "n/a"}
          ch={minute ? TILE_AMOUNT_CH : undefined}
          unit={minute ? "ETH" : undefined}
          hints={[
            minute ? withUsd("All fees, last 60 s", weiToEthNumber(minute.feesWei), price) : "All fees, last 60 s",
            minute ? `${formatInteger(minute.txs)} txs${minute.medianFeeWei ? `, median ${withUsd(formatEth(minute.medianFeeWei), weiToEthNumber(minute.medianFeeWei), price)}` : ""}` : "Collecting the first minute",
          ]}
        />
      </div>
      <LatestAction actions={actions} href={pageHref(name, "base-fee", "owner")} />
    </>
  );
}
