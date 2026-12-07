#!/usr/bin/env bash
# Real-backend local Turso smoke in disposable repositories only.
set -euo pipefail
bin_dir="${1:?usage: smoke.sh BIN_DIR SKILLS_ROOT}"
skills_root="${2:?usage: smoke.sh BIN_DIR SKILLS_ROOT}"
bin_dir="$(cd -- "$bin_dir" && pwd)"
skills_root="$(cd -- "$skills_root" && pwd)"
work_root="$(mktemp -d)"
trap 'rm -rf -- "$work_root"' EXIT
mkdir -p "$work_root/repo" "$work_root/old" "$work_root/zoekt-cache"
export ARC_IDX_CACHE_DIR="$work_root/zoekt-cache"

cd "$work_root/repo"
git init -q
git config user.name "Arc CI"
git config user.email "arc@example.invalid"
echo "baseline" > README.txt
git add README.txt
git -c commit.gpgsign=false commit -qm baseline
mkdir -p .arc

"$bin_dir/arc" db init --repo . > .arc/init.json
python3 -c 'import json; assert json.load(open(".arc/init.json"))["active"] is True'
"$bin_dir/arc" task create --title "smoke test" > .arc/task.json
task_id="$(python3 -c 'import json; print(json.load(open(".arc/task.json"))["id"])')"
"$bin_dir/arc" task transition --id "$task_id" --to ready --expected-version 1 > .arc/ready.json
echo "new code" > feature.go
"$bin_dir/arc" file update --path feature.go --task "$task_id" > .arc/file.json
"$bin_dir/arc" file show --path feature.go > .arc/file-show.json
python3 -c 'import json; assert json.load(open(".arc/file-show.json"))["version"]==1'

# Policy task ID import must be idempotent, and a change must retain its owner.
"$bin_dir/arc" task ensure --id policy-smoke-01 --title "policy smoke (arc-code)" > .arc/policy-task.json
"$bin_dir/arc" task ensure --id policy-smoke-01 --title "policy smoke (arc-code)" > .arc/policy-duplicate.json
python3 -c 'import json; assert json.load(open(".arc/policy-duplicate.json"))["duplicate"] is True'
"$bin_dir/arc" update --changed-only --task policy-smoke-01 > .arc/update.json
python3 -c 'import json; assert json.load(open(".arc/update.json"))["changed_files"]>0'
# This executes the real Zoekt/ctags indexer. Capture results under .arc,
# which is excluded from source-index reconciliation.
"$bin_dir/arc" index flush --repo . > .arc/index-flush.json
python3 -c 'import json; d=json.load(open(".arc/index-flush.json")); assert d["index"]=="healthy" and d["indexed_events"]>0'
"$bin_dir/arc" db status > .arc/index-status.json
python3 -c 'import json; assert json.load(open(".arc/index-status.json"))["pending_events"]==0'
"$bin_dir/arc" event list --resource task --id policy-smoke-01 --limit 10 > .arc/events.json
python3 -c 'import json; a=json.load(open(".arc/events.json")); assert a["count"]==1 and a["events"][0]["kind"]=="task.imported"'
"$bin_dir/arc" db status > .arc/status.json
python3 -c 'import json; a=json.load(open(".arc/status.json")); assert a["active"] and a["pending_events"]==0'

# Unified TursoDB testenv + persistent test account/password + seed entity + arc-wave handoff smoke.
"$bin_dir/arc" testenv init --repo . --env default --kind isolated --url http://127.0.0.1:18080 \
  --db-engine turso --db-path .arc/verify/baseline.turso.db \
  --seed-cmd 'python3 -c "import os, sqlite3; c=sqlite3.connect(os.environ[\"ARC_TEST_DB_PATH\"]); c.execute(\"CREATE TABLE IF NOT EXISTS accounts (id TEXT PRIMARY KEY, email TEXT)\"); c.execute(\"INSERT OR REPLACE INTO accounts VALUES (\\\"U1\\\", \\\"buyer@example.com\\\")\"); c.commit(); c.close()"' \
  --require-table accounts > .arc/testenv-init.json
python3 -c 'import json; t=json.load(open(".arc/testenv-init.json")); assert t["db_engine"]=="turso" and t["db_health"]["integrity_ok"] and t["db_health"]["table_rows"]["accounts"]==1'
"$bin_dir/arc" testenv actor set --repo . --id buyer_a --role buyer --account buyer@example.com --password SmokePass_2026! > .arc/testenv-actor.json
python3 -c 'import json; raw=open(".arc/testenv-actor.json").read(); assert "SmokePass_2026!" not in raw; d=json.loads(raw); assert d["credential_ready"] is True'
"$bin_dir/arc" testenv seed set --repo . --key order_01 --kind order --entity-id ORD-SMOKE-1 --owner buyer_a > .arc/testenv-seed.json
"$bin_dir/arc" testenv status --repo . --verify-db > .arc/testenv-status.json
python3 -c 'import json; s=json.load(open(".arc/testenv-status.json")); assert len(s["envs"])==1 and len(s["actors"])==1 and len(s["seeds"])==1 and s["envs"][0]["db_health"]["integrity_ok"]'
python3 "$skills_root/scripts/arc-wave.py" status --repo . --json > .arc/wave-status.json
python3 -c 'import json; w=json.load(open(".arc/wave-status.json")); te=w["arc_db"]["test_env"]; assert len(te["actors"])==1 and te["actors"][0]["credential_ready"] and len(te["seeds"])==1'

# Independent verification: a separate repository holding a legacy story.db graph.
cd "$work_root/old"
git init -q
git config user.name "Arc CI"
git config user.email "arc@example.invalid"
echo "baseline" > README.txt
git add README.txt
git -c commit.gpgsign=false commit -qm baseline
"$bin_dir/arc" verify init --db .arc/verify/story.db >/dev/null
"$bin_dir/arc" verify import --db .arc/verify/story.db --file "$skills_root/tools/arc-verify/examples/ecommerce-cancel.story.yaml" >/dev/null
"$bin_dir/arc" verify lint-story "$skills_root/tools/arc-verify/examples/ecommerce-cancel.story.yaml" >/dev/null
"$bin_dir/arc" verify play --db .arc/verify/story.db "$skills_root/tools/arc-verify/examples/ecommerce-cancel.story.yaml" --parallel --blind >/dev/null
"$bin_dir/arc" verify completion --db .arc/verify/story.db "$skills_root/tools/arc-verify/examples/ecommerce-cancel.story.yaml" > .arc/completion.json
python3 -c 'import json; c=json.load(open(".arc/completion.json")); assert c["verdict"]=="PASS" and c["ending_unlock_pct"]==100'
"$bin_dir/arc" db migrate --confirm-offline > .arc/migrated.json
python3 -c 'import json; x=json.load(open(".arc/migrated.json")); assert x["active"] and x["migrated_graphs"]==1'
"$bin_dir/arc" db status > .arc/status.json
python3 -c 'import json; x=json.load(open(".arc/status.json")); assert x["graph_count"]==1'
# Physical Policy state cutover in the same migrated Turso database.
mkdir -p .arc/policy/receipts
python3 - <<'PY'
import json
from pathlib import Path
receipt={"task_id":"smoke-task","verdict":"PASS","slug":"smoke","skill":"arc-code"}
state={"active":{"id":"smoke-task","slug":"smoke","skill":"arc-code","receipt":receipt},"history":[]}
Path(".arc/policy/state.json").write_text(json.dumps(state))
Path(".arc/policy/receipts/smoke.json").write_text(json.dumps(receipt))
PY
"$bin_dir/arc" policy state migrate --repo . --confirm-offline > .arc/policy-migrated.json
python3 -c 'import json; p=json.load(open(".arc/policy-migrated.json")); assert p["storage"]=="arc.db" and p["imported_receipts"] >= 1'
"$bin_dir/arc" policy state get --repo . > .arc/policy-state.json
python3 -c 'import json; p=json.load(open(".arc/policy-state.json")); assert p["mode"]=="arc.db" and p["state"]["active"]["id"]=="smoke-task"'
test -d .arc/policy/state.json
test ! -e .arc/policy/receipts
"$bin_dir/arc" db status --repo . > .arc/policy-db-status.json
python3 -c 'import json; p=json.load(open(".arc/policy-db-status.json")); assert p["policy_storage"]=="arc.db" and p["policy_state_version"]==1'
"$bin_dir/arc" policy state migrate --repo . --confirm-offline > .arc/policy-retry.json
python3 -c 'import json; p=json.load(open(".arc/policy-retry.json")); assert p["already_migrated"] is True'

