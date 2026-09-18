import { StageDisplay } from "@/components/StageDisplay";

export default async function DisplayPage({
  params,
}: {
  params: Promise<{ roomId: string }>;
}) {
  const { roomId } = await params;
  return <StageDisplay roomId={Number(roomId)} />;
}
