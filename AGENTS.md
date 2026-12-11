# Telegraf Toolkit — Agent Router

Short, always-on entry point for OpenHands and development agents; not a project diary.

## Operation CWAL version selection

Default: **V2**. Explicit user selection `use CWAL v1` or `use CWAL v2` overrides the default for the session/package. A selection alone is not permission to implement. Unsupported or conflicting selections: stop and clarify. An existing unfinished package pins its version: resume that version unless the user authorizes a deliberate migration; never mix rules or overwrite unfinished work. Check relevant state before mutation or resume; ordinary read-only questions need no full state reconciliation. If both versions have unfinished work, resolve which package is intended before mutation.

Load only the selected router: [V1](versions/v1/AGENTS.md) or [V2](versions/v2/ROUTER.md). Resolve version-owned directives and templates within the selected version directory, not by searching for similarly named root files. For V1, existing target-repository runtime paths in its directives remain relative to the target repository root. V2 uses workflow/v2/ and the target ICC map. Project safety and explicit human restrictions always apply. Version selection changes workflow, not permissions. No automatic migration. Report selected version when initiating or resuming work.

## Authority and commands
- `IDENTITY.md` sets product scope and constraints; accepted ADRs and relevant `docs/` specifications govern their subjects. Surface conflicts for human decision.
- Repository source is authoritative; ICC is a context cache, never execution authorization. Distinguish planned, mocked, implemented and verified.
- `Operation CWAL` → read the selected version router (`versions/v2/ROUTER.md` by default) and execute its authorized work-package lifecycle. Legacy root `operation cwal.md` is retained for V1 compatibility only.
- `BLACK SHEEP WALL` → read the selected version map directive (`versions/v2/MAP.md` by default) and the minimum relevant ICC context. Legacy root `BLACK_SHEEP_WALL.md` is retained for V1 compatibility only.
- Only humans authorize work packages and designate work branches. V2 uses workflow/v2/state.md as sole execution authority; agents may advance the already human-authorized queue only within its recorded scope. Planning alone does not authorize implementation. The legacy Active Work directory is retained for history/V1 compatibility, not a second queue for the migrated Phase 5 package.

## Safety invariants
- Initial baseline is official Telegraf 1.40.1, not a fork. Exact dependency pins and lockfiles; verified production image digests; never floating tags.
- Isolate collector runtimes and historical sync. No implicit deploy, repair, restart or write.
- Count equality does not prove historian integrity; preserve timestamps, series tags and field types.
- Keep privileged credentials server-side; never commit, log, export or expose secrets or browser Docker control.
- Production operations, historian writes/deletes, credential access and architectural exceptions require separate explicit human authorization.

## Autonomous work and Git authority
- Agents execute already human-authorized microtasks **sequentially** on the designated work branch, with actual verification, archive, commit, push and remote checkpoint after each task. After a confirmed `TASK_CHECKPOINTED` state, automatically advance to the next authorized microtask; no intermediate human review or merge gate.
- Once all tasks pass package-level verification, report `WORK_PACKAGE_READY` with branch, SHA, evidence and limitations; **stop**. An unmerged branch checkpoint is not integrated into `main`.
- **PR authority is human-only.** Agents must never create, open, submit, approve or merge a pull request. Humans initiate PRs, enforce review/checks, approve and merge. Existing open PRs do not impose intermediate task gates.
- Direct `main` commits are a narrow **explicitly human-approved initialization/governance exception** only. Application scaffolding, code, features, fixes and tests use an authorized work branch, even during initialization.
- No self-promotion, automatic work-package expansion, force-push, overwrite of concurrent work or change of workflow phase. One writer per work surface, and only one direct-`main` writer.

## Operating posture
- Keep changes within the active task boundaries, with compact context and real test evidence. Missing verification, ambiguous authority, blocking decisions or privileged operations are stop conditions, not successes.
