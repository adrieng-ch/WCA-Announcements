import { StageList } from "@/components/StageList";

export default async function CompetitionPage({
  params,
}: {
  params: Promise<{ compId: string }>;
}) {
  const { compId } = await params;
  return <StageList compId={compId} />;
}
