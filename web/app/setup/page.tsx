import { Suspense } from "react";
import { SetupPanel } from "@/components/SetupPanel";

export default function SetupPage() {
  return (
    <Suspense fallback={<div className="p-8 text-sm text-neutral-500">Loading…</div>}>
      <SetupPanel />
    </Suspense>
  );
}
