# CNB (cnb.cool) Pipeline Syntax, TAPD & PR Review Schema

On-demand detailed reference for `check` alongside `../../_shared/cnb.md`.

---

## 1. `.cnb.yml` Trigger Events

- **Branch-scoped Git/PR/Tag/Schedule triggers** (nested under `<branch-pattern>` such as `main`, `"**"`):
  - `push`, `commit.add` (provides `CNB_NEW_COMMITS_COUNT`), `branch.create`, `branch.delete`
  - `pull_request` (pre-merged), `pull_request.update`, `pull_request.target` (runs using target branch config/code), `pull_request.merged`, `pull_request.mergeable` (protected branch + conflict-free + approved), `pull_request.approved`, `pull_request.changes_requested`, `pull_request.comment`
  - `tag_push`, `auto_tag`, `tag_deploy.*` (requires `.cnb/tag_deploy.yml`)
  - `web_trigger` / `web_trigger_*` (requires `.cnb/web_trigger.yml`), `api_trigger` / `api_trigger_*`, `"crontab: 30 5 * * *"`, `vscode`
- **Repository-global `$` triggers** (nested under `$:`):
  - `issue.open`, `issue.close`, `issue.reopen`, `issue.update`, `issue.comment`, `issue.comment@npc`, `pull_request.comment@npc` (always quote `` `@npc` `` in backticks when mentioning without summoning)

---

## 2. Pipeline & Stage Schema

```yaml
main:
  push:
    - name: ci
      runner:
        cpus: 8                    # RAM = cpus * 2G (default 8c/16G; 1/2/4 for light, 16/32 for heavy)
        tags: cnb:arch:amd64
      docker:                      # Default image if omitted: cnbcool/default-build-env
        image: golang:1.24         # Or docker.build: { dockerfile, by: [go.mod], versionBy: [go.sum] }
      services:
        - docker                   # Docker-in-Docker
      env:
        CGO_ENABLED: "0"
      imports:                     # Secret repository via full HTTPS blob URL
        - https://cnb.cool/<org>/<secret-repo>/-/blob/main/secrets.yml
      lock:
        key: deploy-main
        wait: true                 # Omit to fail fast on concurrent runs
        cancel-in-progress: true
        cancel-in-wait: true       # Keep only latest queued deploy
      retry: 2
      ifModify: ["cmd/**", "internal/**"]
      stages:
        - name: test
          script: go test ./...
          timeout: 15m
          retry: 1
          allowFailure: false
          ifModify: ["**/*.go"]
          if: '[ "$SKIP_TEST" != "true" ]'
          image: golang:1.24       # Stage-level image override (image only)
          jobs: []                 # Optional parallel/grouped jobs inside stage
      failStages: []               # Runs only on pipeline failure
      endStages: []                # Always runs on completion
```

---

## 3. TAPD Reference API & Error Codes

- **URL Pattern**: `https://www.tapd.cn/tapd_fe/{workspace_id}/{type}/detail/{id}` where `type` in `{story, bug, task, iteration}` (stop and ask if URL does not match; never guess IDs).
- **Safe Read Call**:
  ```bash
  resp=$(mktemp)
  code=$(curl --silent --show-error --output "$resp" --write-out '%{http_code}' \
    "${CNB_API_ENDPOINT:-https://api.cnb.cool}/tapd/reference/${workspace_id}/${type}/${id}" \
    -H "Accept: application/vnd.cnb.api+json" \
    -H "Authorization: Bearer $CNB_TOKEN")
  ```
- **Error Mapping** (report clean message + `trace`; never leak internal stack traces or tokens):
  - `2000076`: 项目未启用 TAPD 集成，请联系管理员开启
  - `2000073`: 未绑定 TAPD 账号，请前往个人设置绑定
  - `2000074`: TAPD 授权已过期，请重新绑定
  - `2000075`: 无权限或资源 ID 错误，请检查链接
  - `401` / `403` / `404`: 未登录 CNB 或无权访问目标资源

---

## 4. Strict CNB PR Inline Review Contract

1. **Budget & Coverage**: Review in batches (`<= 30` files or `100,000` chars per batch) — never silently truncate and claim full review. If unreviewed files remain, set `coverage.complete: false` and `status: "partial"`.
2. **Right-Side Anchors Only**: Anchor inline comments strictly to valid **new-file (right-side)** diff lines. For pure-deletion bugs lacking a right-side anchor, write a summary review comment instead of fabricating a line number.
3. **Structured Review Payload** (serialize via JSON encoder to a temp file and post with `--data-binary @payload.json` ONLY when user/host authorized posting):
   ```json
   {
     "status": "passed | partial | needs_modification | critical",
     "coverage": {
       "complete": true,
       "reviewed_files": ["internal/auth/service.go"],
       "unreviewed_files": []
     },
     "issues": [
       {
         "severity": "critical | warning | info",
         "file": "internal/auth/service.go",
         "start_line": 42,
         "end_line": 48,
         "problem": "描述已证实的根因问题",
         "suggestion": "最小修复方案与代码示例"
       }
     ]
   }
   ```
   - `status: "passed"` is valid **only** when `coverage.complete == true` and `issues` is empty. Verify HTTP status and response body before claiming comment publication succeeded.
