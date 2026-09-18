// WCA redirects here after login (WCA_REDIRECT_URI must be
// <web>/oauth/callback). We forward the ?code&state to the Go API's callback,
// which exchanges the code, creates the session, sets the `sid` cookie, and
// redirects back to /setup. We relay its Set-Cookie + Location so the cookie
// lands on this origin.

const API_URL = process.env.API_URL ?? "http://localhost:8080";

export async function GET(req: Request) {
  const url = new URL(req.url);
  const res = await fetch(`${API_URL}/oauth/callback${url.search}`, {
    redirect: "manual",
    headers: { cookie: req.headers.get("cookie") ?? "" },
  });

  const headers = new Headers();
  const loc = res.headers.get("location");
  headers.set("location", loc ?? "/setup");
  const setCookie = res.headers.get("set-cookie");
  if (setCookie) headers.set("set-cookie", setCookie);

  return new Response(null, { status: 302, headers });
}

export const dynamic = "force-dynamic";
