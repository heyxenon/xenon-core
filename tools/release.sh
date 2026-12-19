#!/bin/sh
# Uploads release assets: tools/release.sh <version> [files...]
# release-please creates the release and its notes; this uploads the files onto it.
# If the release is missing, it is created with the commits since the last tag as notes.
# Builds and signing happen on our own machines; no keys go to GitHub.
set -e
[ $# -ge 1 ] || { echo "usage: $0 <version> [files...]" >&2; exit 2; }
version=$1; shift
tag="v$version"
if gh release view "$tag" >/dev/null 2>&1; then
	[ $# -eq 0 ] || gh release upload "$tag" "$@" --clobber
else
	last=$(git describe --tags --abbrev=0 2>/dev/null || true)
	git log --first-parent --format='- %s' ${last:+"$last..HEAD"} |
		gh release create "$tag" "$@" --title "xenon-core $version" --notes-file -
fi
