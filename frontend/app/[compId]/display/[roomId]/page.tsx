import { StageDisplay } from "@/components/StageDisplay";

export default async function DisplayPage({
  params,
}: {
  params: Promise<{ compId: string; roomId: string }>;
}) {
  const { compId, roomId } = await params;
  return <StageDisplay compId={compId} roomId={Number(roomId)} />;
}
