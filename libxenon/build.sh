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
android) gomobile bind -target=android -androidapi 26 -tags=$tags -ldflags="$ldflags -checklinkname=0 -X github.com/jupiterrider/ffi.filename=libffi.so" -o ../../android/app/libs/xenon.aar ./bind ;;
apple)
	# iOS loads only signed code from inside the app, so there ffi opens the
	# libffi framework the app ships instead of writing its own to a cache.
	tmp=$(mktemp -d)
	trap 'rm -rf "$tmp"' EXIT
	gomobile bind -target=ios -tags=$tags,ffi_no_embed -ldflags="$ldflags -X github.com/jupiterrider/ffi.filename=@rpath/libffi.framework/libffi" -o "$tmp/ios/Xenon.xcframework" ./bind
	gomobile bind -target=macos -macosversion=15.0 -tags=$tags -ldflags="$ldflags" -o "$tmp/macos/Xenon.xcframework" ./bind
	rm -rf ../../apple/Vendor/Xenon.xcframework
	xcodebuild -create-xcframework $(printf -- '-framework %s ' "$tmp"/*/Xenon.xcframework/*/Xenon.framework) -output ../../apple/Vendor/Xenon.xcframework
	;;
desktop)
	# Windows loads the Go code as a library; Linux runs it as a process of
	# its own (see cmd/xenon-stdio for why).
	if [ "$(go env GOOS)" = windows ]; then
		go build -buildmode=c-shared -tags=$tags -ldflags="$ldflags" -o ../../desktop/libs/xenon.dll ./cmd/xenon-c
	else
		go build -tags=$tags -ldflags="$ldflags" -o ../../desktop/libs/xenon-stdio ./cmd/xenon-stdio
		# Local models load libffi when Go starts, and not every Linux has
		# libffi.so.8, so the app ships this machine's copy.
		cp -L "$(ldconfig -p | awk '/libffi\.so\.8 /{print $NF; exit}')" ../../desktop/libs/
	fi
	;;
*) echo "usage: $0 android|apple|desktop" >&2; exit 2 ;;
esac
