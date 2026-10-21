"use client";

import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { useCallback, useEffect, useRef, useState } from "react";
import {
  ApiError,
  getSession,
  listLocalCompetitions,
  managedCompetitions,
  searchCompetitions,
  setupCompetition,
} from "@/lib/api";
import type { Competition, LocalCompetition, Session } from "@/lib/types";

export function SetupPanel() {
  const params = useSearchParams();
  const [session, setSession] = useState<Session | null>(null);
  const [local, setLocal] = useState<LocalCompetition[] | null>(null);
  const [managed, setManaged] = useState<{
    list: Competition[];
    msg?: string;
  } | null>(null);
  const [query, setQuery] = useState("");
  const [results, setResults] = useState<Competition[] | null>(null);
  const [note, setNote] = useState<{
    text: React.ReactNode;
    kind: "ok" | "err" | "";
  }>({ text: "", kind: "" });
  const [busy, setBusy] = useState<string | null>(null);

  const loadLocal = useCallback(() => {
    listLocalCompetitions()
      .then(setLocal)
      .catch(() => setLocal([]));
  }, []);

  useEffect(() => {
    getSession()
      .then(setSession)
      .catch(() => setSession(null));
    loadLocal();
  }, [loadLocal]);

  useEffect(() => {
    if (session?.logged_in) {
      managedCompetitions().then((r) =>
        setManaged({
          list: r.competitions,
          msg: r.error
            ? `Couldn't list managed competitions (${r.error}). Use search below.`
            : undefined,
        }),
      );
    }
    const err = params.get("err");
    if (err) {
      setNote({
        kind: "err",
        text:
          err === "not_configured"
            ? "WCA login is not configured."
            : err === "bad_state"
              ? "Login session expired: try again."
              : `Login failed: ${err}`,
      });
    }
  }, [session, params]);

  const load = useCallback(
    async (id: string, force = false) => {
      setBusy(id);
      setNote({ text: `Pulling WCIF for ${id}…`, kind: "" });
      try {
        const r = await setupCompetition(id, force);
        setNote({
          kind: "ok",
          text: (
            <>
              Loaded {r.competition_id}, {r.rooms.length}{" "}
              {r.rooms.length === 1 ? "stage" : "stages"}: {r.rooms.join(", ")}.
              Open the{" "}
              <Link href={`/${r.competition_id}/admin`} className="underline">
                console
              </Link>
              .
            </>
          ),
        });
        loadLocal();
      } catch (e) {
        const inProgress =
          e instanceof ApiError &&
          e.status === 409 &&
          /in progress/i.test(e.message);
        setNote({
          kind: "err",
          text: inProgress ? (
            <>
              A competition is already in progress: loading a new one wipes its
              state and the report.{" "}
              <button
                onClick={() => void loadRef.current(id, true)}
                className="rounded bg-red-600 px-2 py-0.5 text-xs font-semibold text-white"
              >
                Replace anyway
              </button>
            </>
          ) : e instanceof Error ? (
            e.message
          ) : (
            String(e)
          ),
        });
      } finally {
        setBusy(null);
      }
    },
    [loadLocal],
  );
  const loadRef = useRef(load);
  loadRef.current = load;

  const doSearch = useCallback(async () => {
    const q = query.trim();
    if (!q) return setResults(null);
    setResults([]);
    try {
      setResults(await searchCompetitions(q));
    } catch {
      setResults([]);
    }
  }, [query]);

  const compRow = (c: Competition) => (
    <li
      key={c.id}
      className="flex flex-wrap items-center justify-between gap-2.5 border-t border-neutral-200 py-2.5 first:border-t-0 dark:border-neutral-800"
    >
      <span className="min-w-0 flex-1 basis-48">
        <b>{c.name}</b>
        <br />
        <span className="text-[12.5px] text-neutral-500">
          {c.id}
          {c.start_date ? ` · ${c.start_date}` : ""}
          {c.city ? ` · ${c.city}` : ""}
        </span>
      </span>
      <button
        onClick={() => void load(c.id)}
        disabled={busy === c.id}
        className="rounded-lg bg-blue-600 px-3 py-2 text-sm font-semibold text-white disabled:opacity-50"
      >
        {busy === c.id ? "Loading…" : "Use this"}
      </button>
    </li>
  );

  const bareId = /^[A-Za-z0-9]+$/.test(query.trim());

  const account = (
    <Section title="WCA account">
      {!session ? (
        <span className="text-neutral-500">Checking…</span>
      ) : !session.wca_configured ? (
        <details className="text-neutral-500">
          <summary className="cursor-pointer">
            WCA login is off on this server: anyone can load and run a
            competition.
          </summary>
          <div className="mt-2 text-xs">
            To enable it, register an OAuth app at{" "}
            <code className="break-all rounded bg-neutral-200 px-1 dark:bg-neutral-800">
              {session.wca_origin}/oauth/applications
            </code>{" "}
            and set{" "}
            <code className="rounded bg-neutral-200 px-1 dark:bg-neutral-800">
              WCA_CLIENT_ID
            </code>{" "}
            /{" "}
            <code className="rounded bg-neutral-200 px-1 dark:bg-neutral-800">
              WCA_CLIENT_SECRET
            </code>{" "}
            before starting the API.
          </div>
        </details>
      ) : session.logged_in ? (
        <div className="flex items-center gap-3">
          {/* eslint-disable-next-line @next/next/no-img-element -- one small remote WCA avatar, not worth next/image domain config */}
          {session.user?.avatar && (
            <img
              src={session.user.avatar}
              alt=""
              className="h-10 w-10 rounded-full"
            />
          )}
          <span>
            <b>{session.user?.name ?? "WCA user"}</b>{" "}
            {session.user?.wca_id && (
              <span className="text-neutral-500">{session.user.wca_id}</span>
            )}
            <br />
            <a href="/logout" className="text-sm text-neutral-500 underline">
              Sign out
            </a>
          </span>
        </div>
      ) : (
        <a
          href="/login"
          className="inline-block rounded-lg bg-blue-600 px-4 py-2.5 font-semibold text-white"
        >
          Log in with WCA
        </a>
      )}
    </Section>
  );

  return (
    <main className="mx-auto max-w-xl px-5 py-16">
      <h1 className="text-xl font-bold">Round announcements</h1>
      <p className="mt-1 text-sm text-neutral-500">
        Open a competition&apos;s stage displays or organizer console, or load
        one from its WCA schedule.
      </p>

      {/* signing in comes first only when it's what unlocks loading */}
      {session?.wca_configured && !session.logged_in && account}

      {local && local.length > 0 && (
        <Section title="Competitions">
          <ul>
            {local.map((c) => (
              <li
                key={c.id}
                className="flex flex-wrap items-center justify-between gap-2.5 border-t border-neutral-200 py-2.5 first:border-t-0 dark:border-neutral-800"
              >
                <span className="min-w-0 flex-1 basis-48">
                  <b>{c.name}</b>{" "}
                  {c.active ? (
                    <span className="text-emerald-600 dark:text-emerald-500">
                      · live
                    </span>
                  ) : (
                    <span className="text-neutral-500">· finished</span>
                  )}
                  <br />
                  <span className="text-[12.5px] text-neutral-500">
                    {c.id} · {c.room_count}{" "}
                    {c.room_count === 1 ? "stage" : "stages"} · {c.timezone}
                  </span>
                </span>
                <span className="flex gap-2 text-sm">
                  <Link
                    href={`/${c.id}`}
                    className="rounded-lg border border-neutral-300 px-3 py-2 font-semibold dark:border-neutral-600"
                  >
                    Displays
                  </Link>
                  <Link
                    href={`/${c.id}/admin`}
                    className="rounded-lg bg-blue-600 px-3 py-2 font-semibold text-white"
                  >
                    Console
                  </Link>
                </span>
              </li>
            ))}
          </ul>
        </Section>
      )}

      <Section
        title={
          session?.wca_configured
            ? "Your delegated competitions"
            : "Load a competition"
        }
      >
        {session?.wca_configured && session.logged_in && (
          <p className="mb-2 text-[12.5px] text-neutral-500">
            Only competitions you are listed as a delegate of can be loaded.
          </p>
        )}
        {managed?.list && managed.list.length > 0 && (
          <ul>{managed.list.map(compRow)}</ul>
        )}
        {managed?.list && managed.list.length === 0 && !managed.msg && (
          <div className="mb-2 text-sm text-neutral-500">
            You aren&apos;t a delegate of any competitions.
          </div>
        )}
        {managed?.msg && (
          <div className="mb-2 text-sm text-neutral-500">{managed.msg}</div>
        )}

        <div className="mt-1.5 flex gap-2">
          <input
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => e.key === "Enter" && doSearch()}
            placeholder={
              session?.wca_configured
                ? "Filter your delegated competitions"
                : "Search by name, or paste a competition ID"
            }
            className="flex-1 rounded-lg border border-neutral-300 bg-white px-2.5 py-2 text-sm dark:border-neutral-600 dark:bg-neutral-800"
          />
          <button
            onClick={doSearch}
            className="rounded-lg border border-neutral-300 px-4 py-2 text-sm font-semibold dark:border-neutral-600"
          >
            Search
          </button>
        </div>

        {results !== null && (
          <ul className="mt-2">
            {results.length > 0 ? (
              results.map(compRow)
            ) : (
              <>
                <li className="py-2.5 text-[12.5px] text-neutral-500">
                  No matches.
                </li>
                {bareId && (
                  <li className="flex items-center justify-between border-t border-neutral-200 py-2.5 dark:border-neutral-800">
                    <span>
                      Load <b>{query.trim()}</b> by exact ID?
                    </span>
                    <button
                      onClick={() => void load(query.trim())}
                      className="rounded-lg bg-blue-600 px-3 py-2 text-sm font-semibold text-white"
                    >
                      Load
                    </button>
                  </li>
                )}
              </>
            )}
          </ul>
        )}

        {note.text && (
          <div
            className={`mt-2.5 text-sm ${note.kind === "err" ? "text-red-600" : note.kind === "ok" ? "text-emerald-600" : "text-neutral-500"}`}
          >
            {note.text}
          </div>
        )}
      </Section>

      {!(session?.wca_configured && !session.logged_in) && account}
    </main>
  );
}

function Section({
  title,
  children,
}: {
  title: string;
  children: React.ReactNode;
}) {
  return (
    <section className="my-3.5 rounded-xl border border-neutral-200 bg-neutral-50 p-4.5 dark:border-neutral-800 dark:bg-neutral-900/50">
      <h2 className="mb-3 text-[13px] uppercase tracking-wider text-neutral-500">
        {title}
      </h2>
      <div className="text-sm">{children}</div>
    </section>
  );
}
