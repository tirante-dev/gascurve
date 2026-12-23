"use client";

import { useMemo } from "react";
import { feedTotals } from "@/lib/pgaHistory";
import { parseTimeWindow } from "@/lib/timeWindow";
import type { LiveSnapshot, OwnerAction, PricerModel } from "@/types";
import { formatGas, formatGasPerSecond, formatInteger, freshUsdPrice } from "@/utils/format";
import { ConstraintCards } from "./ConstraintCards";
import { FeeFlows } from "./FeeFlows";
import { L1Section } from "./L1Section";
import { LiveHero } from "./LiveHero";
import { mergeActions, PageLead, useNetworkShell } from "./NetworkShell";
import { OwnerActionTimeline } from "./OwnerActionTimeline";
import { HowItWorksLink } from "./PageHeader";
import { ActivitySelection, FeedCard, PgaHistory, seriesPhrase, useKeptActivity } from "./PgaHistory";
import { PricerEquation } from "./PricerEquation";
import { FastFeedCard, PriorityFees } from "./PriorityFees";
import { Prose, Section } from "./primitives";
import { SeriesCharts } from "./SeriesCharts";
import { RangeSelection, TimeZoomControls, type TimeDomain } from "./TimeZoom";

export function ModelSummary({ model, snapshot, network, displayName }: { model: PricerModel; snapshot: Pick<LiveSnapshot, "model" | "legacy"> | null; network: string; displayName: string }) {
  if (model === "legacy") {
    const legacy = snapshot?.model === "legacy" ? snapshot.legacy : undefined;
    return (
      <p>
        The legacy pricer keeps one compute-gas backlog. Each elapsed second drains it at the speed limit. Tolerance multiplied by the speed limit is the floor region; only backlog above that threshold
        adds pressure. Inertia multiplied by the speed limit is the excess backlog that adds 1 to x, then <code>P4(x)</code> multiplies the floor.
        {legacy ? (
          <>
            {" "}For this sample, the speed limit is {formatGasPerSecond(legacy.speedLimit)}, tolerance is {formatInteger(legacy.tolerance)}, inertia is {formatInteger(legacy.inertia)}, and the legacy backlog is {formatGas(legacy.backlog)}.{" "}
          </>
        ) : (
          " The current speed limit, tolerance, inertia, and legacy backlog are unavailable for this sample. "
        )}
        <HowItWorksLink network={network} className="text-accent underline-offset-2 hover:underline" />
      </p>
    );
  }
  if (model === "constraints") {
    return (
      <p>
        The fee is the floor multiplied by <code>P4(x)</code>, and x is the sum over the chain&apos;s constraints of each backlog divided by the product of its target and window. Long windows ratchet on average
        demand, short ones spike on bursts and drain within seconds. A tip moves a transaction ahead of others waiting at the same moment and is paid on top. The explainer uses {displayName}&apos;s current floor and constraint set.{" "}
        <HowItWorksLink network={network} className="text-accent underline-offset-2 hover:underline" />
      </p>
    );
  }
  return (
    <p>
      The api has not identified whether this network uses constraints or the legacy speed-limit pricer. gascurve will not apply either model&apos;s explanation until that is known.{" "}
      <HowItWorksLink network={network} className="text-accent underline-offset-2 hover:underline" />
    </p>
  );
}

/**
 * What the site owes a reader whose pricer is redefined under them: the cards below this describe a
 * set that did not exist a moment ago, and the averages that reached back before it were dropped.
 * Only calls that replace what prices a block raise it, and only from the socket: a change already on
 * screen when the page loaded is history, not news.
 */
export function ParameterChangeNotice({ action }: { action: OwnerAction | null }) {
  if (!action) return null;
  return (
    <div className="vw-card mb-4 p-3 text-sm text-ink-2" role="status">
      Parameters changed at block <span className="num text-ink">{formatInteger(action.block)}</span>. <code>{action.method}</code> replaced what prices a block, so the figures below are the
      new definition and nothing before it is averaged into them.{" "}
      <a className="text-accent underline-offset-2 hover:underline" href="#owner">
        See the owner actions.
      </a>
    </div>
  );
}

/** The owner actions the page lists: all of them, or those in the span selected on a chart. */
function useListedActions(): OwnerAction[] | null {
  const { range, series, actions } = useNetworkShell();
  return useMemo(() => {
    const window = parseTimeWindow(range);
    if (window === null) return actions;
    // The list holds only the newest actions; the series carries every one in its window.
    const known = series.data === null ? actions : mergeActions(actions, series.data.ownerActions);
    return known?.filter((a) => Date.parse(a.at) >= window.from * 1000 && Date.parse(a.at) < window.to * 1000) ?? null;
  }, [range, series.data, actions]);
}

/** The axis every history chart on a page shares: the loaded range, end to end. */
function useHistoryDomain(): TimeDomain | null {
  const { series } = useNetworkShell();
  return useMemo<TimeDomain | null>(() => (series.data && series.data.points.length > 0 ? [series.data.from, series.data.to] : null), [series.data]);
}

export function BaseFeePage() {
  const { name, displayName, smooth, status, model, snapshot, live, changed, range, history, series, actionsState, info } = useNetworkShell();
  const domain = useHistoryDomain();
  const actions = useListedActions();
  return (
    <>
      <PageLead title="Base fee">What the {displayName} pricer charges per unit of gas, why, and how it moved.</PageLead>
      <div className="relative isolate">
        <div className="vw-horizon" aria-hidden="true" />
        <Section id="live" title="Live">
          <LiveHero network={name} live={smooth} status={status} model={model} ownerActions={live.ownerActions} shared={series} />
        </Section>
      </div>

      <Section id="pricer" title="The pricer, live">
        <ParameterChangeNotice action={changed} />
        <ConstraintCards network={name} live={smooth} />
        <div className="mt-6">
          <PricerEquation snapshot={snapshot} model={model} />
        </div>
      </Section>

      <Section id="explainer" title="How the fee works">
        <Prose>
          <ModelSummary model={model} snapshot={snapshot} network={name} displayName={displayName} />
        </Prose>
      </Section>

      <RangeSelection domain={domain} resolution={series.data?.resolution}>
        <Section id="history" title="History">
          {series.error ? <p className="mb-3 text-sm text-critical">Could not load history: {series.error}</p> : null}
          <TimeZoomControls className="mb-3" />
          <SeriesCharts network={name} range={history} series={series.data} loading={series.loading} model={model} />
        </Section>
      </RangeSelection>

      <Section id="owner" title="Owner actions">
        <OwnerActionTimeline actions={actions} explorerUrl={info?.explorerUrl} loading={actionsState.loading} error={actionsState.error} selected={parseTimeWindow(range) !== null} />
      </Section>
    </>
  );
}

/**
 * On Live the last 60 s lead, then the hour behind them. On any other range every figure is that range's,
 * the bid ladder included, so nothing on the page answers for a window the reader did not choose.
 */
export function PriorityFeesPage() {
  const { name, snapshot, live, range, history, info } = useNetworkShell();
  return (
    <>
      <PageLead title="Priority fees">The tips transactions bid on top of the base fee to be ordered ahead of others, what wins and who pays.</PageLead>
      {range === "live" ? (
        <>
          {snapshot === null ? <p className="py-8 text-sm text-ink-2">Waiting for the first sample.</p> : null}
          {snapshot !== null && !snapshot.activity ? <p className="py-8 text-sm text-ink-2">Waiting for the collector&apos;s first minute of transaction activity.</p> : null}
          <PriorityFees snapshot={snapshot} blocks={live.recentBlocks} />
        </>
      ) : null}
      <PgaHistory
        network={name}
        range={history}
        collectTips={snapshot?.activity?.collectTips ?? null}
        ethUsd={snapshot?.ethUsd ?? null}
        nowMs={snapshot ? Date.parse(snapshot.sampledAt) : 0}
        explorerUrl={info?.explorerUrl}
        baseFee={snapshot?.baseFee ?? null}
      />
    </>
  );
}

export function FastFeedPage() {
  const { name, snapshot, history, info } = useNetworkShell();
  const { series, error } = useKeptActivity(name, history);
  const feed = snapshot?.fastFeed;
  const nowMs = snapshot ? Date.parse(snapshot.sampledAt) : 0;
  const ethUsd = snapshot?.ethUsd ?? null;
  // Labelled by the range the loaded series is for, so a range still loading never borrows the next one's name.
  const inRange = useMemo(() => (series?.fastFeed ? { phrase: seriesPhrase(series), ...feedTotals(series.fastFeed) } : null), [series]);
  return (
    <>
      <PageLead title="Fast Feed">Paid early access to the sequencer&apos;s transaction feed: tickets sold on chain in rounds, at a price that moves from round to round.</PageLead>
      <Section id="fast-feed" title="This round">
        {feed ? (
          <FastFeedCard feed={feed} explorerUrl={info?.explorerUrl} inRange={inRange} quote={{ ethUsd, nowMs }} />
        ) : (
          <p className="text-sm text-ink-2">{snapshot === null ? "Waiting for the first sample." : "This chain has no Fast Feed, or its round has not been read yet."}</p>
        )}
      </Section>
      {error && !series?.fastFeed ? <p className="py-4 text-sm text-critical">Could not load ticket history: {error}</p> : null}
      {series?.fastFeed ? (
        <Section id="fast-feed-history" title="Ticket sales">
          <ActivitySelection series={series}>
          {error ? <p className="mb-3 text-sm text-critical">Could not load ticket history: {error}</p> : null}
            <TimeZoomControls />
            <FeedCard series={series} feed={series.fastFeed} price={freshUsdPrice(ethUsd, nowMs)} />
          </ActivitySelection>
        </Section>
      ) : null}
    </>
  );
}

export function FeesPage() {
  const { name, snapshot, history, series, info, model } = useNetworkShell();
  const domain = useHistoryDomain();
  return (
    <>
      <PageLead title="Fee flows">Where the fees went, and what posting batches to L1 cost against what posters paid.</PageLead>
      <RangeSelection domain={domain} resolution={series.data?.resolution}>
        <Section id="fees" title="Fee flows">
          {series.error ? <p className="mb-3 text-sm text-critical">Could not load history: {series.error}</p> : null}
          <TimeZoomControls className="mb-3" />
          <FeeFlows network={name} range={history} snapshot={snapshot} series={series.data} explorerUrl={info?.explorerUrl} model={model} />
        </Section>
        <Section id="l1" title="L1">
          <L1Section network={name} range={history} snapshot={snapshot} series={series.data} />
        </Section>
      </RangeSelection>
    </>
  );
}
