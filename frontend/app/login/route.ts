const API_URL = process.env.API_URL ?? "http://localhost:8080";

// The Go API's /login sets an oauth-state cookie and redirects to WCA's
// authorize page. API_URL is only reachable server-side (it's the cluster-
// internal service in prod), so this has to be fetched here and the
// Location + Set-Cookie relayed to the browser -- redirecting the browser
// straight at API_URL would send it somewhere it can't resolve.
export async function GET(req: Request) {
  const res = await fetch(`${API_URL}/login`, {
    redirect: "manual",
    headers: { cookie: req.headers.get("cookie") ?? "" },
  });
  const headers = new Headers();
  headers.set("location", res.headers.get("location") ?? "/setup");
  const setCookie = res.headers.get("set-cookie");
  if (setCookie) headers.set("set-cookie", setCookie);
  return new Response(null, { status: 302, headers });
}

export const dynamic = "force-dynamic";
