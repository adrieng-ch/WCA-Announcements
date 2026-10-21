import type { Metadata } from "next";
import { ReportView } from "@/components/ReportView";

// The browser names a "Print / PDF" save after the page title, so lead with
// the competition id: "SwissNationals2026 report.pdf".
export async function generateMetadata({
  params,
}: {
  params: Promise<{ compId: string }>;
}): Promise<Metadata> {
  const { compId } = await params;
  return { title: `${compId} report` };
}

export default async function ReportPage({
  params,
}: {
  params: Promise<{ compId: string }>;
}) {
  const { compId } = await params;
  return <ReportView compId={compId} />;
}
