/** @type {import('next').NextConfig} */
const nextConfig = {
  reactStrictMode: true,
  // Self-contained server bundle for the Docker image (.next/standalone/server.js).
  output: "standalone",
  // NOTE: the Go API base URL is read at *runtime* by the route handlers
  // (process.env.API_URL). Do not inline it here via `env:` -- that would
  // bake the build-time value in and break `next start` with a different URL.
};

export default nextConfig;
