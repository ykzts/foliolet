# Agent instructions

## Issues and pull requests

- Work on one issue at a time, in order. Start each issue branch from the current `main` after the preceding issue has landed, and target `main` in the PR.
- Open completed PRs ready for review. Post `@codex review` when the PR is ready and after updates that need another review.
- Treat mergeability checks as read-only. Check the current PR head, CI, approvals, commit signatures, and active branch rules before judging merge readiness.
- Obtain explicit authorization before merging, deleting a shared repository or branch, rewriting shared history, or changing repository settings or permissions. Use squash merges when authorized.

## Commits

- Use Conventional Commits for commit subjects and PR titles. Use signed commits that GitHub reports as Verified.
- When committing on behalf of `ykzts`, use `Yamagishi Kazutoshi <ykzts@users.noreply.github.com>` as the author.
- Add `Assisted-by: OpenAI Codex` as a trailer to Codex-assisted commits and to the PR body so it appears in the default squash commit message.

## CI

- Pin remote actions to full 40-character commit SHAs. Include the corresponding release tag in a comment when available.
- Use an explicit runner OS release, such as `ubuntu-26.04`.
- Run the relevant formatting, test, build, and smoke checks for the change and verify CI against the current PR head.
