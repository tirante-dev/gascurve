import type { ReactNode } from "react";
import { NetworkShell } from "@/components/NetworkShell";

// Every tab of a network renders inside one shell, so moving between them keeps the socket, the block
// ring and the range. The enlarged charts and the explainer sit outside it with their own.
type Props = { children: ReactNode; params: Promise<{ network: string }> };

export default async function Layout({ children, params }: Props) {
  const { network } = await params;
  return <NetworkShell network={network}>{children}</NetworkShell>;
}
