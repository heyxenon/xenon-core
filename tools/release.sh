#!/bin/sh
# Publishes a GitHub release: tools/release.sh <version> [files...]
# Builds and signing happen on our own machines; no keys go to GitHub.
# Notes are the commits on main since the last tag, one line each.
set -e
[ $# -ge 1 ] || { echo "usage: $0 <version> [files...]" >&2; exit 2; }
version=$1; shift
last=$(git describe --tags --abbrev=0 2>/dev/null || true)
git log --first-parent --format='- %s' ${last:+"$last..HEAD"} |
	gh release create "v$version" "$@" --title "xenon-core $version" --notes-file -
