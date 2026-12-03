# Codex Host Adapter

1. Follow root `AGENTS.md`. Prefer deterministic CLI proof (`arc idx`, `arc-wave`, `gate.sh check`, `arc verify`) over prose summaries.
2. Honor `.arc/arc.db` optimistic CAS versions (`--expected-version`) and frozen OpenAPI / Protobuf / SQL contracts.
3. Run `bash ~/.codex/skills/arc-code/scripts/gate.sh check --task <slug>`, `arc update --changed-only`, `arc index flush --repo .`, and `arc-wave handoff` before stopping or switching agents.
4. Before any `git push`, run `check` (`push_summary.py`) and synthesize by **business capability & side effects** with exact `涉及文件` paths per row into three separate Markdown tables: **新增功能（Added）**, **删除与收敛（Deleted — 副作用与影响面）**, and **修改调整（Modified — 原有行为 -> 现在行为）**.
