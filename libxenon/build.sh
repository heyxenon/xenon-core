#!/bin/sh
# Builds the Go side of an app: ./build.sh android, apple or desktop.
# -s -w leaves out Go's debug information, which cuts the library by a quarter.
# ts_omit_peerapiserver leaves out tsnet's peer API, which xenon doesn't use
# and which listens on a real port on Apple devices.
# pion reads Android's network interfaces through anet, which needs
# -checklinkname=0 there (anet README, "Go 1.23.0 or later").
set -e
cd "$(dirname "$0")"
ldflags="-s -w"
tags=ts_omit_peerapiserver
case "$1" in
android) gomobile bind -target=android -androidapi 26 -tags=$tags -ldflags="$ldflags -checklinkname=0" -o ../../android/app/libs/xenon.aar ./bind ;;
apple) gomobile bind -target=ios,macos -tags=$tags -ldflags="$ldflags" -o ../../apple/Vendor/Xenon.xcframework ./bind ;;
desktop)
	lib=libxenon.so
	[ "$(go env GOOS)" = windows ] && lib=xenon.dll
	go build -buildmode=c-shared -tags=$tags -ldflags="$ldflags" -o "../../desktop/libs/$lib" ./cmd/xenon-c
	;;
*) echo "usage: $0 android|apple|desktop" >&2; exit 2 ;;
esac
