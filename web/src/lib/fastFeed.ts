import type { AnsweredRange, FastFeed, FastFeedHistory, SeatCost, TicketSale } from "@/types";
import { formatInteger, formatPercent, toBigInt } from "@/utils/format";
import { roundCountdown, tokenAmountNumber } from "./pga";
import { rangePhrase } from "./pgaHistory";

/** One point of the round chart. `tickets` is per round, so folded rounds keep the scale of single ones. */
export type RoundRow = { t: number; round: number; rounds: number; tickets: number; buyers: number; renewed: number | null; priceMin: number | null; priceMax: number | null };

export function roundRows(h: FastFeedHistory): RoundRow[] {
  const price = (raw: string | null) => (raw === null ? null : tokenAmountNumber(raw, h.decimals));
  return h.points.map((p) => ({
    t: p.t,
    round: p.round,
    rounds: p.rounds,
    tickets: p.tickets / p.rounds,
    buyers: p.buyers / p.rounds,
    renewed: p.tickets > 0 ? p.renewed / p.tickets : null,
    priceMin: price(p.priceMin),
    priceMax: price(p.priceMax),
  }));
}

/** The axis of the round chart, and the time a drag on it selects. A bar is drawn centred on its round's
 * start, so the selection runs half a bar later than the axis: dragging over a bar picks that round. */
export function roundAxis(rows: readonly RoundRow[], roundSeconds: number): { axis: [number, number]; selects: [number, number] } | null {
  if (rows.length === 0) return null;
  const half = (rows[0].rounds * roundSeconds) / 2;
  const last = rows[rows.length - 1];
  const [start, end] = [rows[0].t, last.t + last.rounds * roundSeconds];
  return { axis: [start - half, end], selects: [start, end + half] };
}

/** What a history covers: its range, the rounds a selection touched, or how many it reached back for when the range held too few. */
export function historyPhrase(range: AnsweredRange, h: FastFeedHistory): string {
  if (range === "custom") return h.firstRound === h.lastRound ? `round ${formatInteger(h.lastRound)}` : `rounds ${formatInteger(h.firstRound)} to ${formatInteger(h.lastRound)}`;
  return h.extended ? `last ${formatInteger(h.total.rounds)} rounds` : rangePhrase(range);
}

/** Who can buy at `nowMs`: the last round's holders for `left` more, everyone, or nobody known yet. */
export function salePhase(feed: FastFeed, nowMs: number): { phase: "holders"; left: string } | { phase: "open" } | null {
  const opens = Date.parse(feed.holdersEndAt ?? "");
  if (!Number.isFinite(opens) || roundCountdown(feed.roundEndAt, nowMs) === null) return null;
  const left = opens > nowMs ? roundCountdown(feed.holdersEndAt!, nowMs) : null;
  return left === null ? { phase: "open" } : { phase: "holders", left };
}

/** One price against another as a signed percentage: "+4.9%", "no change". */
export function priceMove(next: string, price: string): string {
  const now = Number(toBigInt(price));
  if (now <= 0) return "n/a";
  const share = Number(toBigInt(next)) / now - 1;
  if (Math.abs(share) < 0.0005) return "no change";
  return `${share > 0 ? "+" : "-"}${formatPercent(Math.abs(share))}`;
}

/** The live sales ahead of the fetched ones, newest first, each once. */
export function mergeSales(live: readonly TicketSale[], fetched: readonly TicketSale[], limit: number): TicketSale[] {
  const seen = new Set<string>();
  return [...live, ...fetched]
    .filter((s) => {
      const key = `${s.txHash}:${s.logIndex}`;
      if (seen.has(key)) return false;
      seen.add(key);
      return true;
    })
    .slice(0, limit);
}

/** The windows whose price is known for nearly every round: a sum over half of them is no cost of holding a seat. */
export function pricedSeats(costs: readonly SeatCost[]): SeatCost[] {
  return costs.filter((c) => c.rounds > 0 && c.priced >= c.rounds * 0.9);
}
