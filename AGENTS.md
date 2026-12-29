# Agent instructions

## Issues and pull requests

- Follow the order requested for the task and respect dependencies between issues. Use the current `main` as the default PR base.
- Open completed PRs ready for review. Post `@codex review` when the PR is ready and after updates that need another review.
- Treat mergeability checks as read-only. Check the current PR head, CI, approvals, commit signatures, and active branch rules before judging merge readiness.
- Follow the user's authorization and any stated conditions for merges, deletions, shared-history changes, and repository settings or permissions. A single request can authorize a batch or an automated workflow. Confirm the scope only when authorization for a needed operation is unclear. Use squash merges.

## Commits

- Use Conventional Commits for commit subjects and PR titles. Use signed commits that GitHub reports as Verified.
- Mark breaking changes with `!` after the type in commit subjects and PR titles, such as `feat!:` or `fix!:`. A change is breaking if existing users must act on an upgrade. For example, increasing `schemaVersion` is breaking because existing `--database` files can no longer be used as they are.
- For a breaking change, add a `BREAKING CHANGE:` footer to the PR body that describes the impact and the upgrade options in one paragraph. The PR title and body become the squash commit message, from which Release Please creates the release notes.
- When committing on behalf of `ykzts`, use `Yamagishi Kazutoshi <ykzts@users.noreply.github.com>` as the author.
- Add `Assisted-by: OpenAI Codex` as a trailer to Codex-assisted commits and to the PR body so it appears in the default squash commit message.

## Documentation

- Keep the README focused on what users need to run Foliolet: supported features, Foliolet-specific setup and examples, differences from Contentful, and current limitations. When readers need details about shared behavior, link to the relevant Contentful documentation and describe only what users need to use Foliolet.

## CI

- Pin remote actions to unabbreviated commit object IDs. Include the corresponding release tag in a comment when available.
- Pin the runner to a specific OS release.
- Run the relevant formatting, test, build, and smoke checks for the change and verify CI against the current PR head.
