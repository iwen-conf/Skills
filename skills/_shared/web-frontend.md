# Web Frontend Engineering Standard (2026.12 Baseline)

Applied by `arc-plan`, `arc-code`, `arc-verify`, and `arc-audit` on Web frontends alongside [tech-stack.md](./tech-stack.md), [ui-system.md](./ui-system.md), [contract.md](./contract.md), and [api-contract.md](./api-contract.md).

## 1. Scope & 2026.12 Review Decisions (`适用边界与定稿结论`)

- **Greenfield Web Projects & New Modules**: All three scenarios (后台管理 / 官网 / C 端产品) unify on **`shadcn/ui` (Base UI primitives)**. **Ant Design (`antd`) and MUI (`@mui/*`) are completely removed and banned.**
- **Existing / Legacy Repositories**: Follow the repository's current stack unless migration is explicitly authorized.
- **Key Locked Decisions**:
  - **TypeScript pinned at `6.0` (`strict`), do not upgrade to `7.x` yet**: TS 7.0/7.1 transitions compiler APIs; locking TS 6.0 keeps AST/codegen/ecosystem tooling deterministic while `vp check` handles fast static checks.
  - **`Orval >= 8.53.0` (Hard Security Floor)**: Versions `< 8.53.0` have a CVSS 9.6 RCE vulnerability in the Zod generator (`x-orval` overrides). Always pin `>= 8.53.0` and **only consume trusted OpenAPI specs from our own backend**.
  - **Exclusively `Vite+` (`vp`) — Zero ESLint / Prettier**: All formatting, linting (`jsx-a11y` + type-aware checks), typecheck, test, and build steps run exclusively via **`vp`** (`Oxfmt` + `Oxlint` + `Vitest` + `Vite 8.4`, including native `.astro` formatting in Oxfmt 0.83+) paired with **`bun`** (`bun.lock`, `vp dlx`). **Do not install or configure `eslint` or `prettier`.**
  - **Exclusively `ego-browser` for Live Browser Verification**: All agent browser inspection, auth flows, and `375 / 768 / 1280` viewport visual checks run solely through **`ego-browser` (ego lite)** ([host-env.md](./host-env.md) §5), paired with in-repo **Playwright 1.65** for scripted E2E. **Do not use Chrome DevTools MCP.**

## 2. Universal Base Stack (`通用基础栈`)

| 层 | 定稿 (`2026.12 Locked`) | 硬红线与禁用项 |
|---|---|---|
| 语言 / 构建 / 工具链 | **TypeScript 6.0 (`strict`)、React 19.3、Vite 8.4 (`Vite+` / `vp` + `bun`)** | 用 `vp create` / `vp dev` / `vp check` / `vp test` / `vp build` / `vp dlx` 与 `bun install` (`bun.lock`)；**严禁 `eslint`、`prettier`、`npm`、`yarn`、`npx`、`pnpm dlx`** |
| 路由与 URL 状态 | **TanStack Router 1.x**（`validateSearch` 管筛选 / 分页 / 排序 / Tab） | 官网用 Astro 文件路由；直接传 Zod 4 Standard Schema（**禁 `nuqs`、`@tanstack/zod-adapter`**） |
| 服务端状态 | **TanStack Query 5** | 服务端缓存唯一来源，**禁止把接口响应镜像塞进 Zustand** |
| 接口层 | **Orval `>= 8.53.0`**（TS 类型、Query hooks、Zod 4、MSW v2） | 单一 `orval.config.ts`；**禁止手写 `fetch`/`axios`/`useEffect` 取数**，**禁止手改生成目录**，**只用自家可信后端 OpenAPI 文档** |
| 客户端状态 | **Zustand 5** | 仅存纯客户端临时 UI 状态（弹窗、侧栏折叠、主题、多选） |
| 表单与校验 | **React Hook Form 7 + Zod 4** | 后台、官网、C 端三类场景统一使用 |
| UI / 样式 / 图标 | **shadcn/ui（Base UI 底层）+ Tailwind CSS 4.3 + `lucide-react`** | 使用 `@tailwindcss/vite` + CSS `@import "tailwindcss";`；**严禁 `antd`、`@mui/*`、`@astrojs/tailwind`、`tailwind.config.js` 或混用多套图标库** |
| 测试 | **Vitest 5.1 (`vp test`) + Testing Library + Playwright 1.65 + MSW v2** | Orval 生成的 MSW handlers **仅限测试环境使用**，严禁打进生产包或当接口静默兜底 |
| 质量 / 无障碍 / 监控 | **`vp check` (Oxlint `jsx-a11y` + Oxfmt + 类型检查)、`@axe-core/playwright`、Sentry** | C 端加 **PostHog**；**严禁 `oxlint-disable` / `@ts-ignore` 绕过门禁** |

## 3. Three-Scenario Matrix (`三类场景`)

| 维度 | 后台管理 (Admin) | 官网 (Official / Marketing) | C 端产品 (Consumer App) |
|---|---|---|---|
| 框架 | **Vite 8.4 SPA** | **Astro 7.5 (`>= 7.4.14`) + React 19.3 岛屿**（`client:visible`/`client:idle`，禁全页 `client:load`） | **Vite 8.4 SPA** |
| UI | **shadcn/ui (Base UI)** | **shadcn/ui + Magic UI**（MIT；禁非标协议 Aceternity） | **shadcn/ui (Base UI)** |
| 表格 | **TanStack Table（shadcn Data Table）** | 不需要 | 按需 |
| 图表 | **shadcn charts（Recharts）** | 不需要 | 按需 |
| 动效 | 仅必要功能过渡（遵守 `prefers-reduced-motion`） | **Motion (`motion/react`)** | **Motion (`motion/react`)** |
| 重点 | `beforeLoad` 路由权限守卫（后端会话权威）、标准 CRUD 模板 | SEO、静态首屏与性能预算 | **PostHog** 埋点、乐观更新、零布局偏移骨架屏 |

- **后台复杂组件工作量预留**：级联选择（Cascader）、树形选择（Tree Select）等复杂后台控件需基于 `shadcn/ui`（Base UI）原语组合封装，或从兼容 Base UI 的可信 registry 挑选；`arc-plan` 拆卡时必须单独预留封装与无障碍测试工时，禁止为省事回退引入 `antd`。
- **动效导入红线**：统一从 `motion/react` 导入（**严禁旧包 `framer-motion`**），且同一 DOM 节点禁止混用 Motion 与 CSS `transition`。

## 4. AI Toolchain Configuration (`AI 工具配置`)

- **shadcn/ui**：官方 MCP + 官方 skill（`vp dlx skills add shadcn/ui`）。2026 年 10 月新增 `Trace`、`Code Block` 与 `AI Elements`，构建 AI 交互界面时直接复用。
- **TanStack**：TanStack 官方 MCP（按主版本对齐 Router / Query / Table 文档）。
- **官网场景**：Astro Docs MCP（`https://mcp.docs.astro.build/mcp`）、Motion 官方辅助（`vp dlx motion-ai`）。
- **浏览器实跑验证**：**仅使用 `ego-browser`（ego lite）** 配合仓内 Playwright（**禁止引入 Chrome DevTools MCP 或默认拉起 Chrome**）。
- **设计规范与无障碍审查**：遵循仓内 [ui-system.md](./ui-system.md)（Linear x Apple Notes 标准）、`vp check` 内置 `jsx-a11y` 规则集与 `gate.sh` `web-ui-a11y` 静态门禁。

## 5. Project `AGENTS.md` Template (`新建项目可直接复制`)

后台管理与 C 端项目默认写入以下 `AGENTS.md`（官网项目将框架改为 `Astro 7.5 + React 19.3 岛屿 + Magic UI + Motion`，删掉 TanStack 路由和 Orval 数据两节即可）：

```md
# 技术栈
React 19.3 / TypeScript 6.0 strict / Vite 8.4 (Vite+ vp + bun) / TanStack Router + Query
Orval >= 8.53.0 / Zustand 5 / React Hook Form 7 / Zod 4 / shadcn/ui (Base UI) / Tailwind 4.3

# 工具链
- 统一用 vp (vp dev / vp check / vp test / vp build / vp dlx) + bun (bun.lock)
- 严禁引入 eslint、prettier、npm、yarn

# 数据
- 接口只用 Orval 生成的 hooks，禁止手写 fetch 和 useEffect 取数
- 禁止手改生成目录；接口文档只用自家后端的可信来源
- 筛选、分页、Tab 放 search params；Zustand 只存 UI 状态

# UI
- 只用 shadcn/ui (Base UI)，禁止引入 antd、MUI 等其他组件库
- 操作用 button，跳转用 Link，输入配 label；禁止给 div/span 绑 onClick
- 布局用 grid/flex + gap；禁止用 absolute 和负 margin 排卡片
- 不写固定高度；文本容器加 min-w-0；z-index 用预设层级
- 点击区域至少 44px；处理 hover、focus-visible、disabled、loading、空、错误状态

# 认证
- 会话由后端管理（HttpOnly Cookie，禁止 localStorage 存 Token）；路由守卫写在 beforeLoad

# 依赖与安全
- 新增依赖先说明理由，经确认后安装；不用 beta 版本
- 提交 bun.lock 与项目级 bunfig.toml（3 天发布冷却期 + 默认关闭安装脚本）

# 完成标准
- vp check（Oxfmt + Oxlint jsx-a11y + 类型检查）与 vp test 通过
- Playwright 用 getByRole / getByLabel 定位，并通过 @axe-core/playwright 扫描
- 用 ego-browser / Playwright 在 375、768、1280 三个宽度截图，确认无重叠和横向滚动
```

## 6. Dependency Security & Automated Hard Gates (`依赖安全与四道机器门禁`)

1. **供应链防投毒（Lockfile + 冷却期 + 禁安装脚本）**：
   - 提交 `bun.lock`，CI 强制 `bun install --frozen-lockfile`。
   - **必须在项目根目录提交 `bunfig.toml`**（Bun 存在忽略全局 `$HOME/.bunfig.toml` 的问题，禁止只配全局）：
     ```toml
     [install]
     minimumReleaseAge = 259200 # 新发布版本冷却 3 天（单位：秒）
     ignoreScripts = true       # 默认关闭 postinstall 等生命周期脚本
     ```
     （存量 `pnpm` 仓库对应配置 `minimumReleaseAge: 4320` 分钟 + `ignore-scripts=true`。）
   - **版本核实边界**：`Orval >= 8.53.0` 与 `Astro >= 7.4.14`（默认 `7.5`）为强制安全底线（`gate.sh` 自动拦截低版本）；`Motion`、`Magic UI`、`Zustand`、`TanStack Table`、`Sentry`、`PostHog` 等建项目时以实际安装的最新稳定版为准并由 `bun.lock` 锁死。
2. **`vp check` + `gate.sh` 静态无障碍与技术栈门禁**：在 `vite.config.ts` 中开启 `vp` 的 `typeAware` / `typeCheck` 与 Oxlint `plugins: ["jsx-a11y"]`（`no-static-element-interactions`、`click-events-have-key-events`、`prefer-tag-over-role`、`anchor-is-valid`、`label-has-associated-control` 设为 `"error"`）。`gate.sh` 同时拦截 `oxlint-disable`、`<div|span onClick>`、`<div role="button">`、`<a href="#">`、`framer-motion`、`transition-all`、无 `focus-visible` 的 `outline-none`、`tabIndex > 0`、禁缩放 viewport、禁粘贴 `onPaste`，以及 `package.json` 新增 `antd`/`@mui/*`/`eslint`/`prettier` 或低版本 `orval`/`astro`。
3. **语义化定位与运行时 WCAG 扫描**：Testing Library 与 Playwright 仅用 `getByRole` / `getByLabel` 定位交互控件；关键页面与弹窗必须跑 `@axe-core/playwright`（0 违规）及 `Tab`/`Enter`/`Space` 键盘可达性验证。
4. **`375 / 768 / 1280` 三视口实跑截图与几何防重叠**：通过 `ego-browser` 与 Playwright 校验 `document.documentElement.scrollWidth <= window.innerWidth`、同级卡片 `boundingBox()` 零重叠、触控目标 `>= 44x44px` 并留存截图。
