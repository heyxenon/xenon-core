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
	lib=libxenon.so
	[ "$(go env GOOS)" = windows ] && lib=xenon.dll
	go build -buildmode=c-shared -ldflags="$ldflags" -o "../../desktop/libs/$lib" ./cmd/xenon-c
	;;
*) echo "usage: $0 android|apple|desktop" >&2; exit 2 ;;
esac
