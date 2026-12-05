# 1. Record decisions in ADRs, not in code comments

- Status: accepted
- Date: 2026-12-04

## Context

The code had 964 comments outside the API docs. 572 said what the code already said. 375 held a reason or an outside fact. 15 named a known limit (`shortcut:`), and 2 named code that no longer exists. A comment next to a hack lets the hack stay and spread. A reason in a comment is hard to find and goes stale without a test failing.

## Decision

1. **Allowed comments.** Doc comments of exported identifiers in library packages (including trailing comments of exported fields and constants), package docs, tool directives (`//go:build`, `//go:embed`, `//nolint`), and generated files. These are the API documentation on pkg.go.dev.
1b. **Function docs and steps.** A doc comment on any function or method starts with its name and has 3 lines at most. A function body can hold one-line labels `// Step N: ...` or `// Step N.M: ...` that name the stages of its flow. They tell what and in what order, never why: a reason still goes into an ADR. The user chose this on 2026-12-06, and `internal/commentlint` checks the form (`FuncDoc`, `Step`).
2. **Everything else goes.**
   - A tautology or a stale comment: delete it.
   - A known limit: open a GitHub issue, and add a test that shows the limit when that is cheap. Delete the comment.
   - A reason or an outside fact: write it into an ADR in this folder, with the code and the test that it concerns. Delete the comment.
   - A licence or attribution: put it in `THIRD_PARTY_NOTICES.md`.
3. **Ratchet.** `internal/commentlint` sorts comments by kind. `TestCommentRatchet` counts the comments that the rule bans in each package and compares them with `internal/commentlint/testdata/baseline.txt`. More comments than the baseline fail the test. Fewer fail too, until `UPDATE_COMMENT_BASELINE=1 go test ./internal/commentlint` lowers the baseline. The update never raises a count.
4. **Repeat.** The `/delete-comment` skill (`.claude/skills/delete-comment`) lists, sorts and deletes comments, and proves that only comments changed.

## Consequences

- A reader finds the reasons in `docs/adr`, by package or by test name.
- A new limit is an issue, not a comment.
- Of the 15 limits found on 2026-12-04, 7 are fixed. The other 8 are decisions in ADR 3, 7, 9 and 12, with their reasons.
- An ADR names symbols and tests, not line numbers, so it stays true while the code moves.
