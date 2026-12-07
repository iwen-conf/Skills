# Merge, Migration, Transfer & Release Playbook

On-demand companion to [contract.md](./contract.md). Load when resolving branch merges, retiring/migrating files or behaviors, running remote transfers (`wcp` / `rsync`), or reporting multi-channel releases.

## 1. Merge by Behavior (`按业务行为合并`)

- Inspect both branches/worktrees and their valid regressions before choosing a merge direction.
- Translate `ours`/`theirs`, "use master", replacement, and cleanup into concrete **user/caller effects** before presenting a choice.
- Honor an already selected strategy while preserving requirements it did not revoke; report any incompatible capability explicitly instead of silently choosing whole files.
- Backups prove recoverability only—never permission to retire behavior or runtime equivalence.

## 2. Deletion & Behavior-Preserving Migration

- An explicitly requested retirement, or removal of code/files made redundant by an authorized behavior-preserving change, can proceed without asking again.
- Trace callers, exports, dynamic references, CI/configuration, and remaining tests; preserve validation/error handling and move valid assertions with their behavior.
- Only tests exclusive to an authorized retired capability may be retired with it.
- Record exact authorized file removals via `gate.sh check --allow-delete <path>` (records existing authorization; never creates it).
- Minimal code and fewer files are implementation goals, never evidence that a business capability is disposable.

## 3. Working-State Protection & Host Sync Boundaries

- Treat pre-existing dirty/untracked work, user edits, registered accounts/seeds, credentials, manifests, ledger/history, and initial diagnostic failure evidence as protected. Fixing tools or tests never permits wiping these.
- Normal synchronization updates only declared, verified installed hosts and managed content; it cannot infer installation from residual directories.
- A partial source directory is not a full mirror: never run `rsync --delete` against a larger destination root. Use exact authorized cleanup paths and a readable recovery copy when replacement could discard user content.

## 4. Transfer Purpose, Designated Tools (`wcp` / `rsync`) & Deploy Pre-Checks

- Separate **source synchronization to a build workspace** from **binary/release-archive upload**.
- Follow the user's specified tool after checking its executable, transport, and endpoints; **never** silently interpret `wcp` as `scp` or substitute `rsync`.
- Use `rsync` only when incremental directory synchronization is justified, never as a blanket upload default; `--delete` requires a complete corresponding source root and an authorized removal scope.
- If the specified tool is unavailable, state the affected operation and continue independent authorized work.
- Before authorized remote deploy/upload, inspect target deploy, healthcheck, and auto-rollback scripts and verify CLI flag support (`--version`). Verify the target artifact after copying; installation/restart remains a separate authorized action.

## 5. Multi-Layer Distribution & Completion Honesty

- Never collapse **source**, **CI**, **package**, **installed runtime**, **release asset**, **deployed channel**, and **public-thread state** into one "done" claim—report each layer separately.
- Close multi-item requests or ship chains with a numbered completion ledger (`done / not applicable / remaining`).
- Reconcile every requested item and preserved behavior against current-revision evidence. Names like "e2e", route counts, mocks, exit `0`, historic green logs, package installation, or backups do not prove a real user journey or hardware upgrade.
- Keep initial failures; distinguish assertion failures, harness/build failures, external failures, later requirement changes, and authorized retirement. Report `FAIL` / `BLOCKED` / `NOT_RUN` with the affected requirement and the next evidence needed.
