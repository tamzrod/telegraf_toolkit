# Historical V2 state — superseded, not execution authority

The prior V2 state at 01acb5de9b58e96b5ab0c299bda0a5435215cddf incorrectly retained P5-011 TASK_IN_PROGRESS while the root handoff and Active Work had no pending tasks. Its original contents are preserved in Git at that SHA. For the human-requested Phase 5 corrective package, the repository's root AGENTS.md and operation cwal.md govern execution and the authoritative queue is workflow/active_work/README.md plus handoff.md. No separate V2 task or migration is authorized. Do not resume P5-011 from this historical file. Consult current root pointers rather than copying their changing state here.

## Target-specific configuration (CWAL V2 installation, 2026-12-09)

Repository: telegraf_toolkit (local development repository)
Branch: phase-5/corrective-integration (current development branch at installation time)
Trusted upstream: origin/phase-5/corrective-integration
Package: NONE — no V2 package authorized; existing unfinished work is governed by root AGENTS.md and workflow/active_work/README.md
Authority / scope: CWAL V2 framework installed as experimental developer tooling only; not a production certification; no work package authorized by this installation
CURRENT: NONE
Status: IDLE
Project safety: All safety invariants in root AGENTS.md apply and override CWAL defaults (Telegraf 1.40.1 baseline, no implicit deploy/repair/restart/write, historian integrity rules, server-side credentials, human-only PR authority, no force-push)
ICC map: Existing ICC/INDEX.md preserved; reuse only under verified provenance per versions/v2/MAP.md; no implicit bootstrap
