const API_URL = process.env.API_URL ?? "http://localhost:8080";

export async function GET(req: Request) {
  const res = await fetch(`${API_URL}/logout`, {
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
