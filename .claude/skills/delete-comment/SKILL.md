---
name: delete-comment
description: Audit the Go comments of piezotone and remove the implementation comments. Use when TestCommentForm fails, when a change adds comments, or when the user asks to clean up, audit or delete comments.
---

# Delete comments

Rules: ASD-STE100 Simplified Technical English, no em dashes, no emoji. One Conventional Commit per component. Do not push.

1. List the comments with `go/ast`, not grep. `TestCommentForm` in `comments_test.go` lists each comment that breaks the rules of AGENTS.md:
   `go test -run CommentForm .`
2. For each comment, read `git blame` and the commit message of the commit that added it (`git log -1 --format=%B <commit>`). The commit message often has the evidence.
3. Put each comment in one class and act:
   - Tautology (the code shows it): delete it.
   - Stale (no longer true): check the claim first. If it shows a bug, write a failing test. Then delete the comment.
   - Excuse (it allows a hack, for example a workaround for a dependency bug): test whether the hack is still needed (remove it and run the tests). Delete the comment. Draft an issue and show it to the user before `gh issue create`.
   - Decision (a non-obvious reason): if a test can state it, put it in the test name, subtest name or failure message. Otherwise add it to the ADR of the component in `docs/adr` (Nygard format) with the evidence. Then delete the comment.
   - Doc comment (of a function, method, type, field, constant or variable) or a step line (`// Step N: ...` inside a function): keep it if it is true and brief. A citation of a source goes here or in the ADR.
4. Replace the "what" with a name: a function for a block, a named constant for a number, a named boolean for a condition, a named type for a `[2]int` key. Do not split code into shallow functions only to remove a comment.
5. Prove the behaviour did not change:
   - `go test ./...`, `go vet ./...`, `gofmt -l .`, the golden tests.
   - MIDI reader: the old against new Lakh comparison of the local `reference-check` skill (all files the same).
   - Decoders: `decdiff.py` of `reference-check` (all variants with no length difference and no lag).
   - `pitch.go`, `spectrum.go`, `salience.go`, `notes.go` and `drums.go`: the 54 recordings of `reference-check` (`scripts/compare/pcm`) and `go test -run '^$' -bench FromPCM -count 8` with benchstat.
   - `testdata/gen.go`: `go run testdata/gen.go` in `cmd/piezotone` must leave `testdata/in` unchanged.
6. Report the comment lines before and after, the lines added and removed, and the issues to file.
