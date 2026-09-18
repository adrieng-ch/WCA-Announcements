import { cookies } from "next/headers";
import { redirect } from "next/navigation";
import { AdminConsole } from "@/components/AdminConsole";
import type { Session } from "@/lib/types";

const API_URL = process.env.API_URL ?? "http://localhost:8080";

// Reads are open everywhere else in this app, but the organizer console
// shows live per-competition operational detail, so gate the page itself
// (not just the action buttons) behind the same session the API already
// enforces for mutations. No-op in dev/LAN mode (WCA login not configured).
export const dynamic = "force-dynamic";

export default async function AdminPage() {
  const cookieHeader = (await cookies()).toString();
  const res = await fetch(`${API_URL}/api/session`, {
    headers: { cookie: cookieHeader },
    cache: "no-store",
  });
  const session = (await res.json()) as Session;

  if (session.wca_configured && !session.logged_in) {
    redirect("/login");
  }

  if (session.wca_configured && !session.is_operator) {
    return (
      <div className="p-8 text-sm text-neutral-600 dark:text-neutral-400">
        Signed in as <b>{session.user?.name}</b> — not listed as a delegate of this competition.{" "}
        <a href="/logout" className="text-blue-600 underline dark:text-blue-400">
          Sign out
        </a>
      </div>
    );
  }

  return <AdminConsole />;
}
