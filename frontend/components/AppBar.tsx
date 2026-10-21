"use client";

import Link from "next/link";
import { useEffect, useState } from "react";
import { getCompetitionSession } from "@/lib/api";
import type { CompetitionSession } from "@/lib/types";

// The one header every competition page shares (not the TV display, which is
// full-screen): where you are, the way to the other pages, who you're signed
// in as. Page-specific controls go in `actions`, a second row of their own,
// so the top row reads the same everywhere.

export type Page = "stages" | "console" | "report";

const tabs: { page: Page; label: string; href: (c: string) => string }[] = [
  { page: "stages", label: "Stages", href: (c) => `/${c}` },
  { page: "console", label: "Console", href: (c) => `/${c}/admin` },
  { page: "report", label: "Report", href: (c) => `/${c}/report` },
];

export function AppBar({
  compId,
  title,
  page,
  status,
  actions,
}: {
  compId: string;
  /** the competition's display name, once known */
  title?: string;
  page: Page;
  /** live indicators next to the account (clock, connection) */
  status?: React.ReactNode;
  /** this page's own controls: the second row */
  actions?: React.ReactNode;
}) {
  const [session, setSession] = useState<CompetitionSession | null>(null);
  useEffect(() => {
    getCompetitionSession(compId)
      .then(setSession)
      .catch(() => {});
  }, [compId]);

  return (
    <header className="sticky top-0 z-20 border-b border-neutral-300 bg-white print:hidden dark:border-neutral-700 dark:bg-neutral-900">
      <div className="flex flex-wrap items-center gap-x-5 gap-y-2 px-5 py-2.5">
        <div className="flex min-w-0 items-baseline gap-1.5 text-[15px]">
          <Link
            href="/"
            className="shrink-0 text-neutral-500 hover:text-blue-600 dark:hover:text-blue-400"
            title="all competitions"
          >
            Competitions
          </Link>
          <span className="text-neutral-400">/</span>
          <Link href={`/${compId}`} className="truncate font-semibold">
            {title || compId}
          </Link>
        </div>

        <nav aria-label="pages" className="flex gap-1 text-sm">
          {tabs.map((t) => (
            <Link
              key={t.page}
              href={t.href(compId)}
              aria-current={t.page === page ? "page" : undefined}
              className={`rounded-md px-2.5 py-1 ${
                t.page === page
                  ? "bg-neutral-200 font-semibold text-neutral-900 dark:bg-neutral-800 dark:text-neutral-100"
                  : "text-neutral-600 hover:bg-neutral-100 dark:text-neutral-400 dark:hover:bg-neutral-800"
              }`}
            >
              {t.label}
            </Link>
          ))}
        </nav>

        <span className="flex-1" />
        {status}
        <Account session={session} />
      </div>
      {actions && (
        <div className="flex flex-wrap items-center gap-x-4 gap-y-2 border-t border-neutral-200 px-5 py-2 text-sm dark:border-neutral-800">
          {actions}
        </div>
      )}
    </header>
  );
}

function Account({ session }: { session: CompetitionSession | null }) {
  if (!session?.wca_configured) return null; // open dev/LAN mode: no accounts
  if (!session.logged_in)
    return (
      <a
        href="/login"
        className="rounded-md bg-blue-600 px-2.5 py-1 text-sm font-semibold text-white"
      >
        Log in
      </a>
    );
  return (
    <span className="flex items-center gap-2 text-sm">
      {/* eslint-disable-next-line @next/next/no-img-element -- one small remote WCA avatar */}
      {session.user?.avatar && (
        <img
          src={session.user.avatar}
          alt=""
          className="h-6 w-6 rounded-full"
        />
      )}
      <span className="hidden sm:inline">{session.user?.name}</span>
      {!session.is_operator && (
        <span
          className="text-xs text-amber-600"
          title="not a delegate of this competition: read-only"
        >
          read-only
        </span>
      )}
      <a href="/logout" className="text-neutral-500 hover:underline">
        Sign out
      </a>
    </span>
  );
}
