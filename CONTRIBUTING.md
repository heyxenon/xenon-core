# Contributing

Test with Go: `go test -short ./...` in `libxenon` and in `common/generate`, as CI does. In `libxenon`, CI also runs `go vet -tags store ./...` and `go test -short -tags store -run TestStore ./tools/ ./plugins/ ./internal/usage/`. Run `gofmt`, `go vet` and `golangci-lint run` (its settings are in `.golangci.yml`) too, and `shellcheck` on any shell script you change.

## Branches and pull requests

- One feature or fix per pull request, on its own branch from `main`: `feature/<name>`, `fix/<name>` or `docs/<name>`.
- Fixes and review comments go into the same pull request, not a new one.
- Commit subjects are one line, in conventional form: `feat(update): xenon updates itself`, `fix: ...`, `docs: ...`.
- The pull request says what changed and why in a sentence or two, and one line on how you tested it.
- If an app needs this change, merge it here first; the app's pull request then moves its `core` submodule to it.

## Code

- Plain code: small functions, plain control flow, names that say what a thing is.
- A comment says why, in one plain line. It does not narrate what the code does or its history.
- Every word the apps show lives in `common/words/en.json` in xenon-core. To translate, edit `common/words/<language>.json` (such as `es.json`, or a new file named by the language's tag) with the same keys, and send a pull request. A word left out shows in English. Generated files are gitignored, except `libxenon/internal/words/english.go`: after you change `en.json`, run `common/generate` and commit it too.
- Write "xenon" in lower case in the apps and in text.
- Add a test for logic of ours that nothing else checks. Skip tests of thin wrappers or of library behaviour.
- Prefer a maintained library to new code of your own.

By contributing you agree to follow the [code of conduct](https://github.com/heyxenon/.github/blob/main/CODE_OF_CONDUCT.md).

## Licence

By sending a pull request you agree that your contribution is licensed under the [AGPL-3.0](LICENSE), and you sign the [contributor licence agreement](https://github.com/heyxenon/heyxenon/blob/main/CLA.md) once in each repository, by a comment the CLA bot asks for. You keep your copyright.
