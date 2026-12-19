import type { Metadata } from "next";
import { OverviewPage } from "@/components/OverviewPage";
import { networkPageMetadata } from "@/lib/seo";
import { isChainIdParam } from "@/utils/network";

// Props are typed by hand rather than with Next's generated PageProps helper so
// the standalone typecheck (which excludes .next) sees the same shape as the build.
type Props = { params: Promise<{ network: string }> };

export async function generateMetadata({ params }: Props): Promise<Metadata> {
  const { network } = await params;
  return networkPageMetadata(network, "overview", !isChainIdParam(network));
}

export default function Page() {
  return <OverviewPage />;
}
