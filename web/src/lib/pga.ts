import type { BlockPoint } from "@/types";
import { formatDuration, formatGwei, formatInteger, formatPercent, formatSignificant, toBigInt, weiToEthNumber } from "@/utils/format";

/** The live tips chart: the last two minutes in bars of two seconds. */
export const TIP_WINDOW_S = 120;
export const TIP_BAR_S = 2;

export type TipBar = {
  /** Seconds before the newest block, at the start of the bar: negative, the hero chart's convention. */
  x: number;
  /** Tips paid, in millionths of an ETH. */
  tips: number;
  txs: number;
  tipped: number;
  /** Highest tip per gas in the bar, in wei. */
  max: string;
};

/**
 * Tips per bar over the window ending with the newest block. Every bar is present, so a quiet stretch
 * reads as zero; a block whose receipts were not aggregated adds nothing.
 */
export function tipBars(blocks: readonly BlockPoint[]): TipBar[] {
  if (blocks.length === 0) return [];
  const end = Math.floor(blocks[blocks.length - 1].ts / TIP_BAR_S);
  const count = TIP_WINDOW_S / TIP_BAR_S;
  const bars: TipBar[] = Array.from({ length: count }, (_, i) => ({ x: (i + 1 - count) * TIP_BAR_S, tips: 0, txs: 0, tipped: 0, max: "0" }));
  for (const block of blocks) {
    const bar = bars[count - 1 - (end - Math.floor(block.ts / TIP_BAR_S))];
    const a = block.activity;
    if (!bar || !a) continue;
    bar.tips += weiToEthNumber(a.tipsWei) * 1e6;
    bar.txs += a.txs;
    bar.tipped += a.tipped;
    if (toBigInt(a.tipMax) > toBigInt(bar.max)) bar.max = a.tipMax;
  }
  return bars;
}

/** When the newest bar ends, in unix seconds: the moment the bars count back from. */
export function tipBarsEnd(blocks: readonly BlockPoint[]): number {
  return blocks.length === 0 ? 0 : (Math.floor(blocks[blocks.length - 1].ts / TIP_BAR_S) + 1) * TIP_BAR_S;
}

/** Below this a tip is quoted in wei: wallets that only mean to outbid zero tip 1 or 10 wei. */
const WEI_BELOW = 100_000n;

/** A tip per unit of gas: "0.0008 gwei", or "10 wei" where gwei would be a row of zeros. */
export function formatTipPrice(wei: string): string {
  const w = toBigInt(wei);
  return w < WEI_BELOW ? `${formatInteger(Number(w))} wei` : `${formatGwei(w)} gwei`;
}

/** What a tip adds to the base fee: "+4.0%", or "90x" once a percentage would run to four digits. */
export function tipOverBase(tipWei: string, baseFeeWei: string): string {
  const base = Number(toBigInt(baseFeeWei));
  if (base <= 0) return "n/a";
  const share = Number(toBigInt(tipWei)) / base;
  if (share >= 10) return `${formatSignificant(share, 2)}x`;
  return share > 0 && share < 0.0005 ? "<+0.1%" : `+${formatPercent(share)}`;
}

/** A part of a whole as a percentage, "n/a" of nothing. Takes counts or wei strings. */
export function shareOf(part: number | string, whole: number | string): string {
  const w = Number(whole);
  return w > 0 ? formatPercent(Number(part) / w) : "n/a";
}

/** What to call the rolling hour: shorter than an hour while the collector has not been running that long. */
export function hourLabel(since: string | null | undefined, sampledAt: string): string {
  const seconds = (Date.parse(sampledAt) - Date.parse(since ?? "")) / 1000;
  return Number.isFinite(seconds) && seconds < 57 * 60 ? `last ${formatDuration(Math.max(60, Math.round(seconds / 60) * 60))}` : "last hour";
}

/** Time left in a ticket round as "12:05", null once it is over and the next one has not been read. */
export function roundCountdown(endAt: string, nowMs: number): string | null {
  const left = Math.floor((Date.parse(endAt) - nowMs) / 1000);
  if (!(left >= 0)) return null;
  const pad = (n: number) => String(n).padStart(2, "0");
  const h = Math.floor(left / 3600);
  return `${h > 0 ? `${h}:` : ""}${pad(Math.floor((left % 3600) / 60))}:${pad(left % 60)}`;
}

/** An amount of a token from its smallest unit, as a float in whole tokens. */
export function tokenAmountNumber(raw: string, decimals: number): number {
  const unit = 10n ** BigInt(decimals);
  const v = toBigInt(raw);
  return Number(v / unit) + Number(v % unit) / Number(unit);
}

/** An amount of a token from its smallest unit: "0.0714", "22,355". */
export function formatTokenAmount(raw: string, decimals: number): string {
  return formatSignificant(tokenAmountNumber(raw, decimals), 4);
}
