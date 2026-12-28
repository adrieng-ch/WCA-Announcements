// Next 16 removed `next lint`; this is the flat ESLint config it expects.
// Run with `pnpm lint` (eslint .).
//
// NOTE: eslint-config-next pulls in typescript-eslint, which does not yet
// support TypeScript 7.x. Until that lands (or `typescript` is pinned to 6.x),
// `pnpm lint` will error out — `pnpm typecheck` (tsc) and `pnpm build` are
// unaffected.
import next from "eslint-config-next/core-web-vitals";

const config = [
  { ignores: [".next/**", "node_modules/**", "next-env.d.ts"] },
  ...next,
];

export default config;
