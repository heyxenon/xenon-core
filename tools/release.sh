#!/bin/sh
# Signs and uploads release files: tools/release.sh <version> [files...]
# release-please creates the release and its notes; this uploads the files onto it.
# If the release is missing, it is created with the commits since the last tag as notes.
# Builds and app signing happen on our own machines; no keys go to GitHub.
# Each file also gets a Sigstore bundle (<file>.sigstore.json) from cosign's keyless signing:
# the browser asks the releasing maintainer to sign in once per file, and nothing secret is stored.
set -e
[ $# -ge 1 ] || { echo "usage: $0 <version> [files...]" >&2; exit 2; }
version=$1; shift
tag="v$version"
uploads=""
for f in "$@"; do
	command -v cosign >/dev/null || { echo "cosign is needed to sign release files: https://docs.sigstore.dev/cosign/system_config/installation/" >&2; exit 1; }
	cosign sign-blob --yes --bundle "$f.sigstore.json" "$f"
	uploads="$uploads $f $f.sigstore.json"
done
# shellcheck disable=SC2086 # file names without spaces, split on purpose
if gh release view "$tag" >/dev/null 2>&1; then
	[ -z "$uploads" ] || gh release upload "$tag" $uploads --clobber
else
	last=$(git describe --tags --abbrev=0 2>/dev/null || true)
	git log --first-parent --format='- %s' ${last:+"$last..HEAD"} |
		gh release create "$tag" $uploads --title "xenon-core $version" --notes-file -
fi
