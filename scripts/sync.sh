#!/usr/bin/env bash
# Zero-venv installer & verifier for the 6-skill architecture across Claude Code, Codex, Grok Build, Gemini CLI, Pi, and Cursor.
# Delegates all sync, Grok inline bundling, Pi shared-pool dedupe + AGENTS.md managed block sync, and validation to scripts/sync_engine.py.
set -euo pipefail
export PYTHONDONTWRITEBYTECODE=1

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
PROFILES="$ROOT/hosts/host_profiles.json"

usage() {
  cat <<'EOF'
usage: sync.sh [--check] [--prune-extra]
  (no args)      Sync declared installed hosts; preserve third-party skills and unique backups
  --prune-extra  Also archive non-core / unlisted third-party skills into ~/.agents/skills-backup-<timestamp>
  --check        Verify YAML frontmatter, openai.yaml bounds, line budgets, links, script syntax/exec bits, external pins, and host mounts
EOF
}

CHECK_ONLY=0
PRUNE_EXTRA=0

while [ $# -gt 0 ]; do
  case "$1" in
    --help|-h) usage; exit 0 ;;
    --check) CHECK_ONLY=1; shift ;;
    --prune-extra) PRUNE_EXTRA=1; shift ;;
    *) usage >&2; exit 2 ;;
  esac
done

if [ "$CHECK_ONLY" -eq 1 ]; then
  exec python3 "$ROOT/scripts/sync_engine.py" --root "$ROOT" --profiles "$PROFILES" --check
fi

chmod +x \
  "$ROOT/scripts/sync.sh" \
  "$ROOT/scripts/sync_engine.py" \
  "$ROOT/scripts/install_arc.sh" \
  "$ROOT/scripts/arc-wave.py" \
  "$ROOT/skills/arc-code/scripts/gate.sh" \
  "$ROOT/skills/arc-code/scripts/gate_helper.py" \
  "$ROOT/skills/arc-audit/scripts/acceptance_bundle.py" \
  "$ROOT/skills/arc-audit/scripts/cost-and-risk-scan.py" \
  "$ROOT/skills/arc-audit/scripts/security-scan.py" \
  "$ROOT/skills/arc-plan/scripts/check_closure.py" \
  "$ROOT/skills/arc-plan/scripts/closure_formal.py" \
  "$ROOT/skills/arc-plan/scripts/docs_scaffold.py" \
  "$ROOT/skills/arc-plan/scripts/github_health.py" \
  "$ROOT/skills/check/scripts/push_summary.py" \
  "$ROOT/tools/arc/smoke.sh"

ARGS=(--root "$ROOT" --profiles "$PROFILES")
if [ "$PRUNE_EXTRA" -eq 1 ]; then
  ARGS+=(--prune-extra)
fi
exec python3 "$ROOT/scripts/sync_engine.py" "${ARGS[@]}"
