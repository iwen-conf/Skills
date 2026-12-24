# Skills

Six-skill architecture for **Claude Code**, **Codex**, **Grok Build**, **Gemini CLI**, **Pi**, and **Cursor**.

Actions are skills; tech stacks are shared references loaded only when touched.

## Structure

```text
Skills/
├── AGENTS.md                 # Stateless cross-agent handoff, wave execution & push ledger rules
├── skills/                   # 5 global skills + workspace-scoped lazycat (~/Documents/Code/Lazycat) + on-demand ~/.agents/catalog
│   ├── _shared/              # Stack & contract rules loaded on demand:
│   │   ├── contract.md       # Lean hot-path contract (merge/transfer details in merge-and-deploy.md)
│   │   ├── merge-and-deploy.md # Branch merge reconciliation, wcp/rsync transfer & multi-channel release rules
│   │   ├── handoff.md        # .arc/arc.db CAS state machine & arc-wave rules
│   │   ├── host-env.md       # Machine environment reference (Kiri, .60 Rust, vp+bun, remote PG, ego-browser, Lark whiteboard)
│   │   ├── tech-stack.md     # 2026.12 cross-platform tech stack master matrix & supply-chain security floors
│   │   ├── ui-system.md      # Linear x Apple Notes UI standard & anti-slop matrix
│   │   ├── web-frontend.md   # 2026.12 Web baseline (vp+bun, TS 6.0, React 19.3, Astro 7.5, TanStack, shadcn Base UI, Orval >=8.53)
│   │   ├── debugging.md      # Root-cause debugging ladder, bisect, blast sweep & diff audit traps
│   │   ├── api-contract.md   # HTTP, JSON, idempotency & upload rules
│   │   ├── go-conventions.md # Lean Go rules: Explicit Architecture, zero any, comments & SQL CAS (templates in go-examples.md)
│   │   ├── go-examples.md    # On-demand iwen-example directory layout & canonical commented Go templates
│   │   ├── android.md        # Kotlin/Compose, AGP 9, Nav 3, redroid & avdslim
│   │   ├── harmonyos.md      # ArkTS/ArkUI Stage, API 24 baseline & TS migration
│   │   ├── apple-native.md   # Swift/SwiftUI (iOS, iPadOS, macOS, visionOS) & HIG
│   │   └── cnb.md            # CNB (.cnb.yml) pipelines, PR line review & CLI
│   ├── arc-plan/             # Explore code (arc idx) + vet deps + fine-grained 00-11 docs/ & zero-inference parallel leaf cards + R1-R22/TLA+/Quint & waves
│   ├── arc-code/             # Implement, repair, refactor/DB migrations (references/refactor-and-db.md) & UI + gate.sh
│   ├── arc-verify/           # 34-technique polyglot verification (--profile fast|standard|deep) + TLA+/Quint formal + 6D Storyline + arc.db receipts
│   ├── arc-audit/            # 4-submode AI review: design, accept (Browser/GUI SOP + acceptance_bundle.py), domain-scoped sec-cost & arch-ui
│   ├── check/                # Gate-verified Git, pre-push 3-table ledger (push_summary.py), PR, release & CNB (references/)
│   └── lazycat/              # Workspace-only (~/Documents/Code/Lazycat): intake -> boundary -> <=12MB LPK ship (references/manifest-spec.md) & update
├── docs/                     # Fine-grained 00-11 docs taxonomy (bootstrap/init/add-leaf/check --strict-cards) + repo engineering guides
├── hosts/                    # Host profiles & adapters (claude, codex, grok, gemini, pi, cursor)
├── tests/                    # Automated pytest regression suites for gate.sh, arc-wave, docs_scaffold, push_summary & sync.sh
├── tools/                    # Go CLIs: arc, arc-idx, arc-verify
└── scripts/                  # sync.sh (installer & verifier), install_arc.sh & arc-wave.py (wave planner + zero-residue parallel worktree spawn/merge/land/check)
```

## Install & Verify

```bash
bash scripts/sync.sh                  # Sync 5 global skills + allowed externals to 5 hosts, lazycat -> ~/Documents/Code/Lazycat, catalog -> ~/.agents/catalog
bash scripts/sync.sh --prune-extra    # Also archive unlisted/extra skills to ~/.agents/skills-backup-<ts>
bash scripts/sync.sh --check          # Verify frontmatter, openai.yaml bounds, links, 14 scripts & all host roots
python3 skills/arc-plan/scripts/docs_scaffold.py check --repo .   # Validate fine-grained docs/ indexes, recursive links & leaf-card sync
python3 skills/check/scripts/push_summary.py --repo .             # Generate pre-push Added/Deleted/Modified 3-table ledger
.venv/bin/python -m pytest -q                                     # Run Python skill script & gate regression tests
```
