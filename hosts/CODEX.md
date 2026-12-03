# Codex Host Adapter

1. Follow root `AGENTS.md`. Prefer deterministic CLI proof (`arc idx`, `arc-wave`, `gate.sh check`, `arc verify`) over prose summaries.
2. Honor `.arc/arc.db` optimistic CAS versions (`--expected-version`) and frozen OpenAPI / Protobuf / SQL contracts.
3. Run `bash ~/.codex/skills/arc-code/scripts/gate.sh check --task <slug>`, `arc update --changed-only`, `arc index flush --repo .`, and `arc-wave handoff` before stopping or switching agents.
4. Before any `git push`, run `check` (`push_summary.py`) and output three separate Markdown tables: **新增（Added）**, **删除（Deleted & 去向）**, and **修改（Modified）**.
