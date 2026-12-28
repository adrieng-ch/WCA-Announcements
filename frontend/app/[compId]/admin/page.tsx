import { cookies } from "next/headers";
import { redirect } from "next/navigation";
import { AdminConsole } from "@/components/AdminConsole";
import type { CompetitionSession } from "@/lib/types";
import Link from "next/link";

const API_URL = process.env.API_URL ?? "http://localhost:8080";

export const dynamic = "force-dynamic";

export default async function AdminPage({
  params,
}: {
  params: Promise<{ compId: string }>;
}) {
  const { compId } = await params;
  const cookieHeader = (await cookies()).toString();
  const res = await fetch(`${API_URL}/api/competitions/${compId}/session`, {
    headers: { cookie: cookieHeader },
    cache: "no-store",
  });
  const session = (await res.json()) as CompetitionSession;

  if (session.wca_configured && !session.logged_in) {
    redirect("/login");
  }

  if (session.wca_configured && !session.is_operator) {
    return (
      <div className="p-8 text-sm text-neutral-600 dark:text-neutral-400">
        Signed in as <b>{session.user?.name}</b>. You are not listed as a
        delegate of {compId}.{" "}
        <Link
          href="/logout"
          className="text-blue-600 underline dark:text-blue-400"
        >
          Sign out
        </Link>
      </div>
    );
  }

  return <AdminConsole compId={compId} />;
}
