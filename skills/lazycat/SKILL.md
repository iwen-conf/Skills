---
name: lazycat
metadata:
  version: 2.3.0
description: "Lazycat Microserver (懒猫微服) app intake, non-invasive migration, original app baseline, `copy-image`, LPK build (12MB max), store release, and LPK Inspector updates. Triggers on 懒猫微服, Lazycat, LPK打包, lzc-manifest, copy-image, 上架发布."
---

# lazycat

Follow fixed stage gates (`intake -> boundary -> ship` for ports; `original -> ship` for new apps; `update` for LPK Inspector upgrades) and load `references/cheatsheet.md` and `references/manifest-spec.md` before editing `package.yml`, `lzc-build.yml`, or `lzc-manifest.yml`.

Read `../_shared/contract.md` §0: preserve upstream capabilities, persistent volumes, user configuration and valid regressions. A package upgrade must verify its payload and migration path without resetting live data; partial build inputs cannot authorize deletion from the whole build root. Finish the requested stage; building an LPK alone does not authorize store publication, while previously explicit publication authorization remains valid.

## Guardrails

1. **Zero Unauthorized Business Edits**: Port third-party apps strictly via `package.yml`, `lzc-manifest.yml`, `lzc-build.yml`, and wrapper entrypoints after license & Store dedup pass.
2. **LPK & Image Hard Gate**: Final `.lpk <= 12,000,000` bytes; ban `embed:<alias>` and bundled `images/`; sync pullable images via `lzc-cli appstore copy-image` into `registry.lazycat.cloud/...`.
3. **Store, Runtime Proof & Business Delivery Summary**: Declare `unsupported_platforms: [ios, tvos, android]` on desktop-default builds, land login flows authenticated, wire Lazycat Drive picker for file I/O, and never write `*.heiyu.space` domains or credentials into repo files. Summarize `boundary` / `ship` / `update` deliveries by user-visible capability, `上游原行为 -> 懒猫适配行为`, unsupported-platform/feature **side effects**, and exact `涉及文件` (`package.yml`, `lzc-manifest.yml`, `lzc-build.yml`, scripts).
