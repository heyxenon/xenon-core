#!/bin/sh
# Builds the Go side of an app: ./build.sh android, apple or desktop.
# -s -w leaves out Go's debug information, which cuts the library by a quarter.
set -e
cd "$(dirname "$0")"
ldflags="-s -w"
case "$1" in
android) gomobile bind -target=android -androidapi 26 -ldflags="$ldflags" -o ../../android/app/libs/xenon.aar ./bind ;;
apple) gomobile bind -target=ios,macos -ldflags="$ldflags" -o ../../apple/Vendor/Xenon.xcframework ./bind ;;
desktop)
	# Windows loads the Go code as a library; Linux runs it as a process of
	# its own (see cmd/xenon-stdio for why).
	if [ "$(go env GOOS)" = windows ]; then
		go build -buildmode=c-shared -ldflags="$ldflags" -o ../../desktop/libs/xenon.dll ./cmd/xenon-c
	else
		go build -ldflags="$ldflags" -o ../../desktop/libs/xenon-stdio ./cmd/xenon-stdio
	fi
	;;
*) echo "usage: $0 android|apple|desktop" >&2; exit 2 ;;
esac
