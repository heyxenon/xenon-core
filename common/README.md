# common

What every app shares, so they look and read the same.

- `words/`: every string the apps show, in `en.json`, and a file per translation, such as `es.json`, with the same keys. A word a translation leaves out shows in English.
- `icons/`, `logo/`, `fonts/`, `look/`: the icons, logo, Inter font and colours and sizes.
- `generate/`: a Go program that turns the above into the code each app compiles, Kotlin, Swift and C#, and writes the licence notices each app ships.

Gradle, Xcode and `dotnet build` run it on every build. On Apple, also run it once before the first `xcodegen`, which needs the files to exist:

```sh
cd common/generate && go run .
go test ./...
```

Generated files are gitignored, except `libxenon/internal/words/english.go`, which libxenon reads, so it's committed. Change `common/`, not them.
