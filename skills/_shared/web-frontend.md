# Web Frontend Engineering Standard (2026 Baseline)

Applied by `arc-plan`, `arc-code`, `arc-verify`, and `arc-audit` on Web frontends alongside `ui-system.md`, `contract.md`, and `api-contract.md`.

## 1. Scope & Legacy Boundary (`适用边界`)

- **New Web Projects & Independent Modules**: Adopt this 2026 baseline by default. Do **not** introduce Ant Design (`antd`) or competing UI, router, or state libraries.
- **Existing / Legacy Repositories**: Follow the repository's current stack unless a migration is explicitly authorized; never force-rewrite a legacy project unasked.

## 2. Universal Base Stack (`通用基础栈 — 每层唯一选择`)

| Layer | Locked Choice (2026 Default) | Hard Constraints & Banned Alternatives |
|---|---|---|
| Build / Framework | **Vite + React 19 + TypeScript (`strict`)** | Marketing/Official sites use **Astro** + React 19 Islands (keep `.astro` static; hydrate via `client:visible`/`client:idle`, avoid blanket `client:load`) |
| Routing & URL State | **TanStack Router** (`validateSearch`) | Marketing sites use Astro file routing. Store filters/pagination/sorting/tabs in `validateSearch` with Zod 4 Standard Schema directly (**ban `nuqs` and `@tanstack/zod-adapter`**) |
| Server State & Codegen | **TanStack Query + Orval** | Single `orval.config.ts` from OpenAPI -> TS types, TanStack Query hooks, Zod 4 (`override.zod.version: 4` or `'auto'`), MSW v2. **Ban hand-written `fetch`/`axios`/`useEffect` server fetching** and never duplicate API responses into Zustand |
| Client State | **Zustand** | Strictly ephemeral UI state (theme, dialogs, sidebar, selection) |
| Forms & Validation | **React Hook Form + Zod 4** | Pin `@hookform/resolvers >= 5.x/6.x` and `react-hook-form >= 7.70` |
| UI & Styling | **shadcn/ui + Tailwind CSS v4** | Use `@tailwindcss/vite` + CSS-first `@import "tailwindcss";` (**ban `@astrojs/tailwind`, `tailwind.config.js`, `antd`**) |
| Motion | **Motion (`motion/react`)** | Import solely from `motion/react` (`>= 14.2` for GPU-accelerated `x`/`y`/`scale`, or full `transform` string; **ban `framer-motion`**); follow `ui-system.md` curves & reduced-motion rules |
| Testing & Lint / Monitor | **Vitest + Testing Library + Playwright + Vite+ (`vp`: Oxlint/Oxfmt/Vitest, MIT) + Sentry** | ESLint + Prettier fallback for Astro or legacy repos. Orval MSW v2 handlers are **strictly test-only** (never bundle into production or use as silent API fallback) |
| Auth Boundary | **Backend-managed session** | Prefer `HttpOnly; Secure; SameSite` cookies (`credentials: 'include'`); guard routes in `beforeLoad`. **Ban auth tokens in `localStorage`**; frontend guards are UX only — backend RBAC is authoritative |

## 3. Three-Scenario Matrix (`三类场景定稿`)

| Scenario | Framework & Routing | UI & Styling | Table / Form | Charts | Motion | Scenario Specifics & Reference |
|---|---|---|---|---|---|---|
| **后台管理 (Admin)** | Vite + React 19 + TanStack Router | shadcn/ui + Tailwind v4 | TanStack Table + shadcn Data Table + RHF + Zod 4 | shadcn charts (Recharts) | `motion/react` (subtle functional) | Route + button UX guards (backend authoritative), dense tables. Reference: `satnaing/shadcn-admin` (MIT; upgrade/pin Zod 4, add Orval + `vp`, replace `localStorage` auth with backend cookies) |
| **官网 / 营销站 (Marketing)** | Astro (static HTML SEO + file routing + React 19 Islands) | shadcn/ui + Tailwind v4 + Magic UI (MIT; ban custom-licensed Aceternity) | RHF + Zod 4 (contact/lead forms) | None | `motion/react` + Magic UI | Design tokens, perf budget, SEO, sparse island hydration |
| **C 端产品 (Consumer App)** | Vite + React 19 + TanStack Router | shadcn/ui + Tailwind v4 | RHF + Zod 4 | shadcn charts (when needed) | `motion/react` | PostHog analytics, optimistic updates, non-layout-shifting skeletons |

## 4. Verified AI Toolchain (`AI 工具链`)

- **TanStack (Router / Query / Table)**: Official MCP (version-scoped docs) + `llms.txt` + community Router/Query agent skills.
- **shadcn/ui**: Official MCP Server (registry search/install) + shadcn skills.
- **Astro**: Official Docs MCP (`https://mcp.docs.astro.build/mcp`) + `llms.txt`.
- **Motion**: `npx motion-ai` official skill & MCP (`motion/react` convention).
- **Orval**: Single config generating TanStack Query hooks + Zod 4 schemas + MSW v2 handlers.

## 5. Project Hygiene & Conflict Guards (`工程硬红线`)

1. **Pin Stack in Project `AGENTS.md`**: Declare `React 19`, `TypeScript strict`, `Zod 4`, `Tailwind v4`, `shadcn/ui`, `TanStack Router/Query/Table`, `Orval`, `Vite+ (vp)` (plus `Astro + Magic UI` for marketing sites).
2. **Generated Code Is Read-Only**: Never hand-edit `src/api/generated/` or `routeTree.gen.ts`; update OpenAPI specs or route files and regenerate.
3. **Canonical Reference Page First**: Ship one complete reference page per new project (`beforeLoad` auth guard, `validateSearch`, Orval hook, form/table, `loading`/`empty`/`error` states) before scaling sibling pages.
4. **Web Conflict Guards**: Ban dynamic Tailwind v4 `@theme` interpolation (`bg-${color}-500` — use static class maps); never mix Tailwind + CSS Modules or Motion + CSS transitions on the same DOM element; stick to one icon set (`lucide-react` — never mix Heroicons/Font Awesome); virtualize lists `> 50` items (`@tanstack/react-virtual` or `content-visibility: auto`). Follow `ui-system.md` §4 for Grid/Flex layout flow, hit targets, and states.

## 6. Four Automated UI Quality Hard Gates (`四道机器防线`)

1. **Static A11y Lint (`vp check` / Oxlint `jsx-a11y` + `gate.sh`)**: Enable `plugins: ["jsx-a11y"]` in `vite.config.ts` or `oxlint.config.ts` (`eslint-plugin-jsx-a11y` on Astro/ESLint) with `no-static-element-interactions`, `click-events-have-key-events`, `prefer-tag-over-role`, `anchor-is-valid`, and `label-has-associated-control` set to `"error"`. Ban `oxlint-disable` / `eslint-disable` bypasses (`gate.sh` statically blocks both plus `<div|span onClick>`, `<div role="button">`, `<a href="#">`, `framer-motion`, `transition-all`, `outline-none` without `focus-visible`, `tabIndex > 0`, `user-scalable=no`/`maximum-scale=1`, and paste-blocking `onPaste`).
2. **Semantic Locators Only**: In Testing Library and Playwright, locate interactive controls solely via `getByRole` / `getByLabel` (never `data-testid` or CSS selectors for clickable controls).
3. **Runtime WCAG Scan (`@axe-core/playwright`)**: Assert zero `new AxeBuilder({ page }).analyze()` violations on key views and modal/drawer states, paired with keyboard `Tab`/`Enter`/`Space` checks.
4. **3-Viewport Geometry & Screenshots (`375 / 768 / 1280`)**: In Playwright, assert `document.documentElement.scrollWidth <= window.innerWidth`, pairwise `boundingBox()` non-intersection on sibling cards/controls, `>= 44x44` hit targets on touch controls, and save before/after screenshots.
