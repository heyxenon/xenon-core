# common

What every app shares, so they look and read the same.

- `words/`: every string the apps show. Only `words/en.json` is edited by hand; the other languages come from Weblate.
- `icons/`, `logo/`, `fonts/`, `look/`: the icons, logo, Inter font and colours and sizes.
- `generate/`: a Go program that turns the above into the code each app compiles, Kotlin, Swift and C#, and writes the licence notices each app ships.

Gradle, Xcode and `dotnet build` run it on every build. On Apple, also run it once before the first `xcodegen`, which needs the files to exist:

```sh
cd common/generate && go run .
go test ./...
```

Generated files are gitignored. Change `common/`, not them.
