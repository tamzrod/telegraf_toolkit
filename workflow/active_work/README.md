# Active Work — P4-008 stabilization

**STATE:** WORK_PACKAGE_READY
**BRANCH:** `phase-4/post-merge-stabilization`
**CURRENT:** none
**NEXT:** none

Human explicitly authorized P4-008 and designated this branch; ordered queue: P4-008-01.md, P4-008-02.md, P4-008-03.md, P4-008-04.md. Base c25b5124c80fa46964dd212a8b50fa613cff3b50. PR #9 merged; CI run 40967725899 failed in registryapi concurrency test. P4-008-01 investigation, P4-008-02 corrective implementation, P4-008-03 documentation reconciliation and P4-008-04 final verification are checkpointed. P4-008 is WORK_PACKAGE_READY on the branch and is not merged. Human-only PR authority remains. No phase transition authorized.

P4-008-01 checkpointed 2026-11-29: reproduced CI run 40967725899 (403 from a read-side profile/binding TOCTOU during concurrent deletion); evidence in archive/active-work/P4-008-01.md. No production code changed.

P4-008-02 checkpointed 2026-11-29: concurrent profile deletion now returns 404 profile-not-found instead of 403 credential-not-bound; regression tests and evidence in archive/active-work/P4-008-02.md.

P4-008-03 checkpointed 2026-11-29: README, ROADMAP, ICC and two directly affected docs reconciled with Phase 4 PR #9 (merge c25b5124) and the P4-008 CI remediation; evidence in archive/active-work/P4-008-03.md.

P4-008-04 checkpointed 2026-11-29: package-level and CI-equivalent checks pass on the pinned toolchain; all four task files archived; final evidence in archive/active-work/P4-008-04.md.
