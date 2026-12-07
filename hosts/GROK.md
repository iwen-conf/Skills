# Grok Build Host Adapter (Zero-Jump Checklist)

1. Start with `arc-wave status`, `git status --short`, and `arc idx doctor --format json`; search via `arc idx skeleton <paths...>` -> `symbol --exact` -> `impact --prod-only` -> `search --prod-only` -> `ast`.
2. Edit strictly inside `write_scope`; unify `.arc/arc.db` & `arc testenv` on TursoDB (`0600` `.arc/*.local.json`). L0 -> `arc-code` + `gate.sh`; L1/L2 -> `arc-audit` (`design`) -> `arc-code` -> `arc-verify` (`standard|deep`) + fresh-session `arc-audit` (`accept` + `acceptance_bundle.py` + `cost-and-risk-scan.py --diff`).
3. UI edits: clean spacing hierarchy, `44pt/44px` hit targets, `tabular-nums`, `>= 4.5:1` contrast, real `<button>`/`<a>`/`<input>` controls, truthful backend-bound state (no optimistic lies or raw DTO/probe copy).
4. Close with `bash ~/.grok/skills/arc-code/scripts/gate.sh check --task <slug>`, `arc update --changed-only`, `arc index flush --repo .`, and `arc-wave handoff --scope '<paths>'|@<file>` (read `git diff` on `Peer-WIP` ingress).
5. Enforce `contract.md` §0, 3-zone autonomy (Green continuous; Yellow plain-Chinese choices; Red `--delivery-ceiling` + `push_summary.py --require-stage` with 3 business tables + `涉及文件`), `--forbid-pattern`, `--allow-delete`, and safe host sync (never revive uninstalled hosts).
