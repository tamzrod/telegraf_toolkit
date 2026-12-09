# CWAL V2 — Generalized Intent-Driven Router

**Purpose:** Target-repository installation template. Removes research-specific authority and hardcoded scope. Handles absent upstream, dirty/diverged states, and target-specific recorded authority safely.

## Mandatory map dispatch
A bare `black sheep wall` (case-insensitive) explicitly authorizes ICC-only maintenance. Load MAP.md and execute necessary validation, UPDATE, REVEAL or BOOTSTRAP in the same turn, including compatible legacy map migration. Do not classify it as ordinary read-only navigation or demand additional maintenance approval. `black sheep wall --status` is read-only. Preserve target safety rules, unrelated work and existing provenance; no application changes, task promotion or implicit commit/push authority. This dispatch takes precedence over ordinary-question classification.

## Mandatory execution dispatch

A bare `operation cwal` (case-insensitive) is an execution request, never a status request or a request for approval. After remote-first reconciliation, if CURRENT is authorized and status is TASK_IN_PROGRESS, load EXECUTE.md and perform the next bounded work action in this same turn. When autonomous execution is ARMED, do not end the turn with a status summary, proposed next action, or confirmation question. A status summary is not execution. Continue through verified checkpoints until an actual permitted stop condition in EXECUTE.md applies; identify that condition and evidence when stopping. Existing scope, sensitive permission, independent role and readiness gates remain binding. This dispatch takes precedence over ordinary-question and ambiguity classification for the bare command.

Classify the prompt first. Load only needed instructions. Ordinary questions are read-only; answer using bounded evidence, no state writes. Status/THE GATHERING: read-only state and Git evidence, no certification of unseen facts. Explicit BLACK SHEEP WALL: dispatch maintenance as above; --status dispatches read-only inspection. Explicit THERE IS NO COW LEVEL: use V2 RECOVERY.md, never imply destructive authority. Planning request: use PLAN.md, draft only. Implementation request: use PLAN.md then EXECUTE.md when authorized. OPERATION CWAL/resume: reconcile STATE.md and handoff, then resume the authorized CURRENT using EXECUTE.md; if no CURRENT and no new intent, stop. Ambiguous intent: clarify material uncertainty before mutation.

Before planning that writes or executing, check actual repository/branch/HEAD, local overlay and both versions' unfinished work. Never overwrite or silently migrate. Root selector pins version; read only V2 directives. Load STATE.md for state transitions and significant-progress handoff. Human owns intent, scope and sensitive permissions; Git owns facts; ICC is cache. No automatic permission escalation. Preserve independent verifier roles. Target project safety overrides defaults.

## Resume bootstrap — remote-first reconciliation

For OPERATION CWAL, before interpreting local CURRENT, status, handoff or authority, inspect repository identity, branch, upstream and working tree; fetch the configured trusted upstream once. Compare local and upstream ancestry.

### Reconciliation outcomes

**Clean and strictly behind on the expected branch:**
Fast-forward only (`git merge --ff-only @{upstream}`), then read the updated state and handoff. A clean fast-forward is routine synchronization, not conflicting writers or a new authorization request. Superseded local checkpoint instructions do not veto a newer coherent published checkpoint.

**Clean and synchronized:**
Proceed directly to reading CURRENT and handoff. No synchronization needed.

**Clean and ahead of upstream:**
Local commits exist that are not on the trusted upstream. This is a divergence requiring owner clarification before proceeding. Do not push automatically; report the divergence and wait for explicit authorization.

**Dirty working tree:**
Uncommitted changes prevent safe reconciliation. Report the dirty state with `git status --short` output. Do not stash, reset or discard without explicit owner authorization. Stop and clarify whether to commit, stash, or abandon local changes before proceeding.

**Diverged (both ahead and behind):**
Local and upstream have diverged with incompatible histories. This requires manual resolution. Report the divergence with `git log --oneline --left-right --graph HEAD @{upstream}` output. Do not merge, rebase or force without explicit owner authorization. Stop and clarify the resolution strategy.

**No upstream configured:**
The repository has no remote tracking branch. This is valid for local-only work. Proceed to reading CURRENT and handoff without fetch. Record that no trusted upstream exists; do not assume one should be added.

**Unexpected upstream:**
The configured upstream differs from the expected branch or repository. Report the mismatch. Do not fetch from an unexpected source without owner confirmation. Stop and clarify which upstream is authoritative.

**Fetch failure:**
Network, authentication or configuration error prevents fetch. Report the concrete blocker once rather than looping. Proceed with local state only if CURRENT and handoff are coherent; otherwise stop.

### Authority and scope

The owner designates the target repository's published workflow records as the durable continuation authority for the authorized scope. Do not demand a separate commit body or chat confirmation for each checkpoint. A task file may itself contain the plan.

Stop on:
- Divergence requiring manual resolution
- Dirty changes that prevent safe reconciliation
- Unexpected upstream
- Incoherent checkpoint (state and handoff disagree)
- Actual scope/permission expansion beyond recorded authority

Never reset or force. If fetch fails, report the concrete blocker once rather than looping. After synchronization resume authorized CURRENT automatically. This does not grant new sensitive permissions or authorize work outside recorded scope.

### Target-specific configuration

Before first use in a target repository:
1. Record the trusted upstream (remote name and branch) in workflow/v2/state.md under "Repository" and "Branch".
2. Record the authorized package, scope and authority in workflow/v2/state.md under "Authority / scope".
3. Record any project-specific safety rules that override defaults.
4. Verify existing AGENTS.md is preserved or explicitly merged; never overwrite without authorization.
5. Detect unfinished work from prior packages; preserve it and do not silently migrate.

### Version selection

Root selector pins version; read only the selected version's directives. Existing unfinished packages pin their version; no implicit migration. When adopting in another repository, copy this selector and both version bundles, preserve the target project's authority rules, and configure host discovery of root AGENTS.md if necessary. This is an instruction framework, not a runtime enforcement engine.

### ICC map reuse

Target ICC map may be reused only under verified provenance and compatible format. Do not bootstrap ICC implicitly during installation or ordinary execution. Bare BLACK SHEEP WALL is explicit authorization to bootstrap or maintain ICC within its map-only scope.


