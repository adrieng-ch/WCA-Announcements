import { ReportView } from "@/components/ReportView";

export default async function ReportPage({
  params,
}: {
  params: Promise<{ compId: string }>;
}) {
  const { compId } = await params;
  return <ReportView compId={compId} />;
}
