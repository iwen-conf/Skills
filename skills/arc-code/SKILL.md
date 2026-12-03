---
name: arc-code
version: 4.7.0
description: Implement features, evidence-first bug repairs, refactors, APIs, and clean Web or native mobile/desktop UI (Android, HarmonyOS, iOS/macOS, Web) inside `write_scope`, gated by `gate.sh`. Triggers on 写代码, 实现功能, 修复报错, 根因修复, 重构, 前端页面, UI设计, 界面重构, 去AI味, Android开发, 安卓, 鸿蒙开发, HarmonyOS, ArkTS, SwiftUI, iOS开发.
---

# arc-code

Ship the smallest complete diff wired to the real entry point.

## Protocol

1. Read `../_shared/contract.md` and load **only** the `_shared` specs matching touched files:
   - Any Web, mobile, or desktop UI -> `../_shared/ui-system.md`
   - Bugs, regressions, flaky/runtime failures -> `../_shared/debugging.md`
   - Refactoring, renames, SQL queries, ORM, or DB migrations -> `references/refactor-and-db.md`
   - Web frontend (`package.json`, `*.ts`, `*.tsx`, `*.astro`, `vite.config.*`, `orval.config.*`) -> `../_shared/web-frontend.md` + `../_shared/ui-system.md`
   - Go (`*.go`, `go.mod`) -> `../_shared/go-conventions.md` (`iwen-example` Explicit Architecture, zero `any`/`interface{}`, `.go <= 1200` lines, 4-tier `请求体`/`响应体` + internal `// 1. xxx` comments, `只补缺失，不动已有`)
   - HTTP / JSON / Upload API -> `../_shared/api-contract.md`
   - Android (`*.kt`, `build.gradle*`, `AndroidManifest.xml`) -> `../_shared/android.md`
   - HarmonyOS (`*.ets`, `module.json5`, `hvigorfile.ts`) -> `../_shared/harmonyos.md`
   - Apple (`*.swift`, `Package.swift`, `*.xcodeproj`) -> `../_shared/apple-native.md`
2. **Reuse Lookup Before Writing (`禁止重复造轮子`)**: Query stdlib (`slices`, `maps`, `cmp`, `strings`, `time`) and `arc idx search` / `arc idx symbol` before adding helpers. Extract domain-agnostic non-business functions into topic-named shared packages (`pkg/<topic>` or `internal/pkg/<topic>`) with unit tests rather than duplicating private helpers across business packages.
3. **Baseline & Root-Cause Repair (`../_shared/debugging.md`)**: Run `bash ~/.agents/skills/arc-code/scripts/gate.sh start --task <slug>`. State a 1-sentence testable root-cause hypothesis covering all symptoms before editing; prove the fault at `file:line` with a failing test (`bash ~/.agents/skills/arc-code/scripts/gate.sh red ...`) or runtime probe; stop after 3 failed hypotheses or a recurring symptom. Run a Scope Blast sibling sweep (`checked N / fixed M / left K`) and verify through the 5-rung runtime evidence ladder (compile-only never proves UI/artifact fixes).
4. **Scope, Typing & Stack Discipline**: Edit strictly inside `write_scope`; enforce touched stack contracts verbatim (in Go: `../_shared/go-conventions.md` zero `any`/`interface{}`, no ceremonial 1-line getters/wrappers, `.go <= 1200` lines, and 4-tier comment rules); request explicit contract update before changing cross-boundary types.
5. **Real Data & Zero Fabricated Fallbacks (`../_shared/contract.md` §3)**: Bind every production API response, aggregation, chart, and UI view to real queries or real computations with verifiable provenance; ban hardcoded fake data, static mock lists, or silent synthetic fallbacks (return explicit errors or honest empty states).

## Hard Gate

Run `bash ~/.agents/skills/arc-code/scripts/gate.sh check --task <slug>` (pass `--frozen <contract>` when Wave 0 contracts are locked), `arc update --changed-only`, and `arc index flush --repo .` before handoff or completion. For UI changes, also pass `gate.sh` (`web-ui-a11y`) and verify rendered pages in a real browser across `375 / 768 / 1280` viewports (screenshots, zero horizontal overflow/overlap, and keyboard/interactive states via `agent-browser`, Playwright, or Chrome DevTools MCP). Report completed changes per `../_shared/contract.md` §4 by **business capability (`新增功能` / `删除副作用` / `原有行为 -> 现在行为`) + exact `涉及文件` + runtime gate proof** (never a raw file-by-file code diff walkthrough).
