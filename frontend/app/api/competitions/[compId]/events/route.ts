// SSE streaming proxy for one competition. Kept separate from the catch-all
// so the response body is piped straight through without buffering.

const API_URL = process.env.API_URL ?? "http://localhost:8080";

export async function GET(
  req: Request,
  ctx: { params: Promise<{ compId: string }> },
) {
  const { compId } = await ctx.params;
  const res = await fetch(`${API_URL}/api/competitions/${compId}/events`, {
    headers: {
      cookie: req.headers.get("cookie") ?? "",
      accept: "text/event-stream",
    },
    // @ts-expect-error - Node fetch accepts this for streaming responses
    duplex: "half",
    signal: req.signal,
  });

  return new Response(res.body, {
    status: res.status,
    headers: {
      "content-type": "text/event-stream; charset=utf-8",
      "cache-control": "no-cache, no-transform",
      connection: "keep-alive",
    },
  });
}

export const dynamic = "force-dynamic";
export const runtime = "nodejs";
