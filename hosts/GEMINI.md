# Gemini CLI / Antigravity Host Adapter

1. Follow root `AGENTS.md` and `skills/_shared/contract.md` §0. Start with `arc-wave status` (`arc db status` + `arc testenv status` if `.arc/arc.db` exists) and `arc idx doctor --format json`.
2. Code search ladder: `arc idx skeleton <paths...>` -> `symbol --exact` -> `impact --prod-only` -> `search --prod-only` -> `ast` (`arc idx usage` for telemetry).
3. Routing & TursoDB baseline: L0 -> `arc-code` + `gate.sh` (`--profile fast` if tests touched); L1/L2 -> `arc-audit` (`design`) -> `arc-code` + `arc testenv` -> `arc-verify` (`standard|deep`) + clean-session `arc-audit` (`accept`, `acceptance_bundle.py`, `cost-and-risk-scan.py --diff`; `sec-cost` when triggered).
4. Close with `bash ~/.gemini/config/skills/arc-code/scripts/gate.sh check --task <slug>`, `arc update --changed-only`, `arc index flush --repo .`, and `arc-wave handoff --scope '<paths>'|@<file>` (read `git diff` on `Peer-WIP` ingress).
5. Enforce 3-zone autonomy (Green continuous; Yellow plain-Chinese choices; Red `gate.sh --delivery-ceiling` + `push_summary.py --require-stage` with 3 business tables + `涉及文件`), `--forbid-pattern`, `--allow-delete`, truthful UI state, and honest `FAIL`/`BLOCKED`/`NOT_RUN` reporting.
