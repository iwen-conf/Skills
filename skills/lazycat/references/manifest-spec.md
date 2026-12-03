# Lazycat LPK v2 Manifest, Build & Package Schema (`package.yml` / `lzc-build.yml` / `lzc-manifest.yml`)

On-demand field reference for `lazycat`. In LPK v2, **static store metadata lives solely in `package.yml`**, build inputs live in `lzc-build.yml`, and **runtime execution/routing/services live in `lzc-manifest.yml`**.

---

## 1. `package.yml` (Static Store Metadata)

| Field | Required | Hard Constraint |
|---|---|---|
| `package` | Yes | Globally unique reverse-DNS app ID (e.g. `cloud.lazycat.app.demo`) |
| `version` | Yes | Strict semver `x.x.x` (e.g. `1.0.2`) |
| `name` / `description` | Yes | Default display name & concise summary |
| `author` | Yes | If `homepage` is `https://github.com/<owner>/<repo>`, MUST match `<owner>` **char-for-char (case-sensitive)** |
| `license` | Yes | SPDX license (`MIT`, `Apache-2.0`, `GPL-3.0`, etc.) |
| `homepage` / `min_os_version` | Optional | Upstream repo URL; minimum Lazycat OS version (e.g. `1.3.9`) |
| `unsupported_platforms` | Desktop default | Declare `[ios, tvos, android]` unless mobile/TV is explicitly requested and verified |
| `locales` | Recommended | BCP 47 keys (`zh-CN`, `en-US`) containing `name`, `description`, `usage` (document fixed initial login credentials here when auto-login is wired) |

```yaml
package: cloud.lazycat.app.demo
version: 1.0.2
name: Demo App
description: Concise app summary.
author: ExactGitHubOwner
license: MIT
homepage: https://github.com/ExactGitHubOwner/demo-app
min_os_version: 1.3.9
unsupported_platforms:
  - ios
  - tvos
  - android
locales:
  zh-CN:
    name: "演示应用"
    description: "简洁的应用简介。"
    usage: "打开后自动登录预设账号。默认账号：admin@lazycat.local（首次登录可修改）。"
```

---

## 2. `lzc-build.yml` (LPK Packaging Spec)

**Hard Limits**: Final `.lpk <= 12,000,000` bytes; **strictly ban** top-level `images:`, `embed:<alias>`, `images/`, or `images.lock`. Sync container images with `lzc-cli appstore copy-image <image>` and write the returned `registry.lazycat.cloud/...` ref into `lzc-manifest.yml`.

| Field | Type | Notes |
|---|---|---|
| `buildscript` | `string` | Build command/script (`sh build.sh`). **Never** run `lzc-cli project build` inside `buildscript` (infinite recursion). |
| `manifest` | `string` | Path to `./lzc-manifest.yml` |
| `contentdir` | `string` | Packaged content directory (mounted inside container at `/lzcapp/pkg/content`) |
| `pkgout` | `string` | Output directory/file for `.lpk` |
| `icon` | `string` | Icon path — **`.png` only** |
| `compose_override` | object | Optional Compose override (`lzc-os >= 1.3.0`, `lzc-cli >= 1.2.61`) for capabilities/sysctl not in standard manifest |

```yaml
buildscript: sh build.sh
manifest: ./lzc-manifest.yml
contentdir: ./dist
pkgout: ./
icon: ./lzc-icon.png
```

---

## 3. `lzc-manifest.yml` (Runtime, Routing, Injects & Services)

### 3.1 Top-Level Keys & `application`
- Top-level: `application`, `services` (`map[string]ServiceConfig`), `ext_config`, `handlers` (`acl_handler`, `error_page_templates`).
- `application` core fields: `subdomain`, `image` (omit for default `alpine3.21`), `background_task` (default `true`), `multi_instance`, `depends_on` (waits for `healthy` service), `workdir`, `environment`, `public_path` (paths bypassing platform auth), `oidc_redirect_path`, `entries` (localized via `entries.<id>.title`), `file_handler` (`mime`, `actions`), `ingress` (`protocol: tcp|udp`, `port`, `service`, `publish_port`), `usb_accel` / `gpu_accel` / `kvm_accel`.
- `application.health_check`: supports `test_url` (HTTP check without `curl`/`wget`), `start_period`, `timeout`, `disable` (dev only).

### 3.2 `routes` vs `upstreams` (Critical Prefix-Stripping Pitfall)
- **`routes` (`[]string`)** strips the matched path prefix by default (`- /=http://web:3000/`).
- **`upstreams` (`[]UpstreamConfig`)** is required when you must **keep the path prefix** (`disable_trim_location: true`, `lzcos >= v1.3.9`), rewrite Host headers (`use_backend_host: true`), fix WebSockets (`fix_websocket_header: true`), strip headers (`remove_this_request_headers: [Origin]`), or debug 5xx (`dump_http_headers_when_5xx: true`). Prefer concrete internal targets like `http://backend:8080`.

### 3.3 `application.injects` (Zero-Invasion Auto-Login / Adaptation)
- Evaluates `matched = whenMatched && !excludeMatched` (`mode: exact|prefix`, `on: browser|request|response`, `auth_required: true|false` — set `false` for unauthenticated `/login`).
- `do` actions specify `src` (`builtin://<name>`, `file:///lzcapp/pkg/content/...`, `https://...`) and `params` (accessible in injected JS via `__LZC_INJECT_PARAMS__`).

### 3.4 `ext_config` & `services.<name>` Persistence
- `ext_config`: `enable_document_access` (`/lzcapp/document`), `enable_media_access` (`/lzcapp/media`), `enable_clientfs_access` (`/lzcapp/clientfs`), `disable_grpc_web_on_root`, `default_prefix_domain`.
- `services.<name>`: `image` (`registry.lazycat.cloud/...`), `environment`, `entrypoint`/`command` (mutually exclusive with `setup_script`), `binds` (**only `/lzcapp/var/...` and `/lzcapp/cache/...` persist across restarts**; must start with `/lzcapp`), `tmpfs`, `depends_on`, `healthcheck` (`test`, `interval`, `timeout`, `retries`, `start_period` — note `health_check` is deprecated on `services`), `cpus`, `mem_limit`, `shm_size`, `user`, `runtime` (`runc` or `sysbox-runc`; `sysbox-runc` cannot combine with `network_mode: host`).

```yaml
application:
  subdomain: demo
  background_task: true
  depends_on: [backend]
  upstreams:
    - location: /api
      backend: http://backend:8080
      disable_trim_location: true
      fix_websocket_header: true
    - location: /
      backend: http://backend:8080
  health_check:
    test_url: http://backend:8080/healthz
  injects:
    - id: auto-login
      on: browser
      auth_required: false
      mode: prefix
      when: [/login]
      do:
        - src: file:///lzcapp/pkg/content/auto_login.js
          params:
            email: "admin@lazycat.local"
ext_config:
  enable_document_access: true
services:
  backend:
    image: registry.lazycat.cloud/example/demo:1.0.2
    binds:
      - /lzcapp/var/data:/app/data
    healthcheck:
      test: ["CMD", "wget", "-qO-", "http://127.0.0.1:8080/healthz"]
      interval: 10s
      timeout: 5s
      retries: 3
```
