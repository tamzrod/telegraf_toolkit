# Active Work — P4-008 stabilization

**STATE:** IN_PROGRESS
**BRANCH:** `phase-4/post-merge-stabilization`
**CURRENT:** P4-008-02.md
**NEXT:** P4-008-03.md

Human explicitly authorized P4-008 and designated this branch; ordered queue: P4-008-01.md, P4-008-02.md, P4-008-03.md, P4-008-04.md. Base c25b5124c80fa46964dd212a8b50fa613cff3b50. PR #9 merged; CI run 40967725899 failed in registryapi concurrency test. P4-008-01 investigation is verified; no stabilization implementation has been performed yet. Human-only PR authority remains. No phase transition authorized.

P4-008-01 checkpointed 2026-11-29: reproduced CI run 40967725899 (403 from a read-side profile/binding TOCTOU during concurrent deletion); evidence in archive/active-work/P4-008-01.md. No production code changed.
