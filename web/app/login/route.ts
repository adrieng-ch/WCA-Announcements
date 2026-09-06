const API_URL = process.env.API_URL ?? "http://localhost:8080";

// Full-page navigation: bounce the browser to the Go API's /login, which
// redirects on to WCA's authorize page.
export function GET() {
  return Response.redirect(`${API_URL}/login`, 302);
}

export const dynamic = "force-dynamic";
