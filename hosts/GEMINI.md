# Gemini CLI Host Adapter

1. Follow root `AGENTS.md`. Run `arc-wave status` (or `arc capabilities --json && arc db status --repo .` when `.arc/arc.db` exists) before broad exploration.
2. Edit strictly inside the task's `write_scope`; update frozen contracts first when cross-boundary signatures must change.
3. Run `bash ~/.gemini/config/skills/arc-code/scripts/gate.sh check --task <slug>`, `arc update --changed-only`, and `arc index flush --repo .` before stopping or handing off.
4. Before any `git push`, run `check` (`push_summary.py`) and synthesize by **business capability & side effects** with exact `涉及文件` paths per row into three separate Markdown tables: **新增功能（Added）**, **删除与收敛（Deleted — 副作用与影响面）**, and **修改调整（Modified — 原有行为 -> 现在行为）**.
