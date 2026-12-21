"use client";

import type { EthUsd } from "@/types";
import { usdMath } from "@/utils/format";
import { HoverNote, type NoteAlign } from "./primitives";

/**
 * The dollar value of an ETH amount, hovering to the multiplication and the quote behind it. Draws nothing
 * without a fresh quote, so the ETH figure beside it stands alone. `formatEth` is how that figure is drawn
 * and `unit` what it is in, so the working quotes what the reader sees. A block of its own: the panel opens
 * from its line, toward `align`, which a call site picks by the column the figure sits in.
 */
export function Usd({
  eth,
  ethUsd,
  nowMs,
  formatEth,
  unit,
  align,
  alignSm,
}: {
  eth: number;
  ethUsd: EthUsd | null | undefined;
  nowMs: number;
  formatEth?: (eth: number) => string;
  unit?: string;
  align?: NoteAlign;
  alignSm?: NoteAlign;
}) {
  const math = usdMath(eth, ethUsd, nowMs, formatEth, unit);
  if (!math) return null;
  return (
    <HoverNote lines={[math.line, math.provenance]} description={math.description} align={align} alignSm={alignSm}>
      {math.prefix}
      {math.usd}
    </HoverNote>
  );
}
