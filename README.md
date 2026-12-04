# Skills

Six-skill architecture for **Claude Code**, **Codex**, **Grok Build**, **Gemini CLI**, and **Cursor**.

Actions are skills; tech stacks are shared references loaded only when touched.

## Structure

```text
Skills/
├── AGENTS.md                 # Stateless cross-agent handoff, wave execution & push ledger rules
├── skills/                   # Exactly 6 global skills (~560 tokens startup metadata)
│   ├── _shared/              # Stack & contract rules loaded on demand:
│   │   ├── contract.md       # Ownership, simplicity ladder, root-cause & anti-rot gates
│   │   ├── handoff.md        # .arc/arc.db CAS state machine & arc-wave rules
│   │   ├── ui-system.md      # Linear x Apple Notes UI standard & anti-slop matrix
│   │   ├── web-frontend.md   # 2026 Web frontend baseline (Vite/Astro, React 19, TanStack, shadcn/ui, Orval)
│   │   ├── debugging.md      # Root-cause debugging ladder, bisect, blast sweep & diff audit traps
│   │   ├── api-contract.md   # HTTP, JSON, idempotency & upload rules
│   │   ├── go-conventions.md # Go layering, strong typing, comments, concurrency & SQL CAS rules
│   │   ├── android.md        # Kotlin/Compose, AGP 9, Nav 3, redroid & avdslim
│   │   ├── harmonyos.md      # ArkTS/ArkUI Stage, API 24 baseline & TS migration
│   │   ├── apple-native.md   # Swift/SwiftUI (iOS, iPadOS, macOS, visionOS) & HIG
│   │   └── cnb.md            # CNB (.cnb.yml) pipelines, PR line review & CLI
│   ├── arc-plan/             # Explore code (arc idx) + vet deps + lean docs/TLA+/Quint scaffold + R1-R22 closure & waves
│   ├── arc-code/             # Implement, repair, refactor/DB migrations (references/refactor-and-db.md) & UI + gate.sh
│   ├── arc-verify/           # 34-technique polyglot verification (--profile fast|standard|deep) + TLA+/Quint formal + 6D Storyline + arc.db receipts
│   ├── arc-audit/            # 4-submode AI review: design, accept (Browser/GUI SOP + acceptance_bundle.py), domain-scoped sec-cost & arch-ui
│   ├── check/                # Gate-verified Git, pre-push 3-table ledger (push_summary.py), PR, release & CNB (references/)
│   └── lazycat/              # Lazycat intake -> boundary -> <=12MB LPK ship (references/manifest-spec.md) & update
├── docs/                     # On-demand standard docs (00/01/02/03/07/10) + repo engineering guides
├── hosts/                    # Host profiles & adapters (claude, codex, grok, gemini, cursor)
├── tests/                    # Automated pytest regression suites for gate.sh, arc-wave, docs_scaffold, push_summary & sync.sh
├── tools/                    # Go CLIs: arc, arc-idx, arc-verify
└── scripts/                  # sync.sh (installer & verifier), install_arc.sh & arc-wave.py
```

## Install & Verify

```bash
bash scripts/sync.sh                  # Sync 6 skills to Claude / Codex / Grok / Gemini / Cursor (retains third-party skills)
bash scripts/sync.sh --prune-extra    # Also archive unlisted/extra skills to ~/.agents/skills-backup-<ts>
bash scripts/sync.sh --check          # Verify frontmatter, openai.yaml bounds, links, 14 scripts & all host roots
python3 skills/arc-plan/scripts/docs_scaffold.py check --repo .   # Validate on-demand docs/ indexes & relative links
python3 skills/check/scripts/push_summary.py --repo .             # Generate pre-push Added/Deleted/Modified 3-table ledger
.venv/bin/python -m pytest -q                                     # Run Python skill script & gate regression tests
```
