---
name: delete-comment
description: Sort every Go comment of go-opendisplay (or of one package) as tautology, stale, excuse or decision record; delete tautologies and stale comments, turn excuses into GitHub issues, move decisions into docs/adr, and keep the comment ratchet at its baseline. Use for /delete-comment, "clean up the comments", "the comment ratchet fails", or before a release when comments came back.
---

# /delete-comment

Rules for this repository: ASD-STE100 in all text, no em dashes, no emoji, no PII (no MAC address, device name, board model or home path). Check `free -g` first; run the tests through `~/.local/bin/capped -m 4G`.

## The rule

- Allowed: doc comments of exported identifiers in library packages (also trailing comments of exported fields and constants), package docs, directives (`//go:build`, `//go:embed`, `//nolint`), generated files. Also a doc on any function that starts with its name (3 lines at most, kind `func-doc`) and one-line `// Step N:` labels in a body (kind `step`). `internal/commentlint` decides the kind.
- Every other comment is one of four:
  - **Tautology (T):** it says what the code, a name or a test name already says. Delete it.
  - **Stale (S):** it names code or behaviour that is gone. Delete it.
  - **Excuse (E):** it names a known limit or a hack (`shortcut:`, "for now", "until"). Delete it, open an issue, and pin the limit with a test when that is cheap.
  - **Decision record (D):** a reason or an outside fact that the code and its tests cannot show: a firmware or spec citation, a protocol rule, a bug that the code prevents, a measured value, a parity rule. Move it into `docs/adr`, then delete it.
- A licence or attribution goes into `THIRD_PARTY_NOTICES.md`.
- In an API doc, delete or fix only the stale or excuse sentence, by hand.

## Steps

`S` is the session scratchpad. Run from the repository root.

1. Inventory:
   `go run .claude/skills/delete-comment/comments.go list > $S/comments.jsonl`
   Each line has `id` (`path:line`), `kind`, `decl`, `text`, `code` (the code next to it), `unknown` (code-like words that no identifier in the module matches) and `missing` (paths that do not exist). Check `unknown` and `missing` first: they find stale comments.
2. Read every target group, file by file. Targets are the kinds that are not `api-doc`, `package-doc`, `directive`, `generated`, `func-doc` or `step`:
   `jq -r 'select(.kind|IN("api-doc","package-doc","directive","generated","func-doc","step")|not) | "\(.id) \(.kind) \(.text) => \(.code)"' $S/comments.jsonl`
3. Write the classes into `$S/class.txt`, one line per file and class: `path CLASS[.topic] line line ...` (for example `session.go D.sess2 18 21`). The topic names the ADR.
4. Check that each target has exactly one class:
   ```
   jq -r 'select(.kind|IN("api-doc","package-doc","directive","generated","func-doc","step")|not) | .id' $S/comments.jsonl | sort > $S/need
   grep -v '^#' $S/class.txt | awk '{for (i=3;i<=NF;i++) print $1 ":" $i}' | sort > $S/have
   comm -3 $S/need $S/have; uniq -d $S/have
   ```
   All output must be empty.
5. Decisions: for each topic, print the full text of its D comments and add each decision to the ADR of that area (`docs/adr/README.md` lists them). Name symbols and tests, never line numbers of this repository. Check each outside citation against the source at a pinned version (firmware tag, module version in `go.mod`), and write that version into the ADR. Then check that every backticked name in the ADRs exists in the code.
6. Excuses: write one issue text per limit: the limit, where it is, and the test that pins it. Ask the person before you create the issues (`gh issue create`). Put the issue numbers into the ADRs.
7. Delete:
   ```
   grep -v '^#' $S/class.txt | awk '{for (i=3;i<=NF;i++) print $1 ":" $i}' > $S/ids
   go run .claude/skills/delete-comment/comments.go delete < $S/ids
   go run .claude/skills/delete-comment/comments.go same HEAD
   ```
   `delete` keeps directive lines and runs gofmt. `same` must print "only comments changed": the token stream of each file is the same, so the compiler sees the same program. Run `same` before you add or change any code.
8. Check: `gofmt -l`, `go vet ./...`, `capped -m 4G go test ./...`, then `UPDATE_COMMENT_BASELINE=1 go test ./internal/commentlint` to lower the baseline. The update never raises a count.
9. Commit in this order, one concern each: ADRs, the deletion with the lower baseline, the limit tests. Stage by exact path. No attribution lines.
10. Report: the count of each class, the lines removed (`git diff --shortstat`), and the open issues.

## When the ratchet fails

- "N comments, baseline M" with N > M: a new comment came in. Sort it with the rule above. Do not raise the baseline.
- N < M: run `UPDATE_COMMENT_BASELINE=1 go test ./internal/commentlint` and commit the new baseline.

## Past run

2026-12-04: 1,437 groups. 448 API docs, 18 package docs and 4 directives stayed; 3 were in a generated file. Of 964 targets: 572 T, 2 S, 15 E, 375 D. 15 ADRs. Net 1,136 lines removed. The baseline went to 0 in every package.
