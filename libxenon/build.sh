#!/bin/sh
# Builds the Go side of an app: ./build.sh android, apple or desktop.
# android-store and apple-store build the library with the store tag, which
# leaves out what the app stores forbid (network.Store), beside the full one.
# -s -w leaves out Go's debug information, which cuts the library by a quarter.
# -trimpath leaves the builder's folders out, so a build shows no local paths.
# ts_omit_peerapiserver leaves out tsnet's peer API, which xenon doesn't use
# and which listens on a real port on Apple devices.
# pion reads Android's network interfaces through anet, which needs
# -checklinkname=0 there (anet README, "Go 1.23.0 or later").
set -e
cd "$(dirname "$0")"
# USAGE_SECRET is the anonymous usage counts' API secret; without it they are never sent.
# Store builds send no counts, so they never get it.
secret=$USAGE_SECRET
tags=ts_omit_peerapiserver
store=
case "$1" in
*-store) tags=$tags,store store=-store secret= ;;
esac
ldflags="-s -w -X github.com/heyxenon/xenon-core/libxenon/internal/usage.secret=$secret"
# NO_CHATGPT=1 leaves ChatGPT sign-in out, should its terms need that.
[ -z "$NO_CHATGPT" ] || tags=$tags,no_chatgpt
case "$1" in
android | android-store)
	mkdir -p ../../android/app/libs
	gomobile bind -target="${ANDROID_TARGET:-android}" -androidapi 25 -trimpath -tags=$tags -ldflags="$ldflags -checklinkname=0" -o ../../android/app/libs/xenon$store.aar ./bind
	;;
apple-store)
	# The iPhone, watch and Mac store apps; they use the llama and hearing frameworks that apple puts in Vendor.
	mkdir -p ../../apple/Vendor/store
	gomobile bind -target=ios,macos -trimpath -tags=$tags -ldflags="$ldflags" -o ../../apple/Vendor/store/Xenon.xcframework ./bind
	;;
apple)
	gomobile bind -target=ios,iossimulator,macos -trimpath -tags=$tags -ldflags="$ldflags" -o ../../apple/Vendor/Xenon.xcframework ./bind
	# llama-server for local models: the Mac app runs it from its Frameworks;
	# the iPhone app runs it inside itself.
	lib=$(../llama/build.sh macos-arm64)
	rm -rf ../../apple/Vendor/llama-macos ../../apple/Vendor/llama.xcframework
	mkdir -p ../../apple/Vendor/llama-macos
	cp "$lib"/llama-server "$lib"/*.dylib ../../apple/Vendor/llama-macos/
	cp -R "$(../llama/build.sh ios)"/llama.xcframework ../../apple/Vendor/
	# Hearing's libraries, which Go opens from the Frameworks folder too.
	rm -rf ../../apple/Vendor/hearing-macos ../../apple/Vendor/SherpaOnnxC.xcframework ../../apple/Vendor/onnxruntime.xcframework
	mkdir -p ../../apple/Vendor/hearing-macos
	cp "$(../hearing/build.sh macos-arm64)"/* ../../apple/Vendor/hearing-macos/
	cp -R "$(../hearing/build.sh ios)"/*.xcframework ../../apple/Vendor/
	;;
desktop)
	# Windows loads the Go code as a library; Linux runs it as a process of
	# its own (see cmd/xenon-stdio for why). llama-server for local models runs
	# beside it, and hearing's libraries are beside it too.
	if [ "$(go env GOOS)" = windows ]; then
		go build -buildmode=c-shared -trimpath -tags=$tags -ldflags="$ldflags" -o ../../desktop/libs/xenon.dll ./cmd/xenon-c
		lib=$(../llama/build.sh windows-x64)
		cp "$lib"/llama-server.exe "$lib"/*.dll ../../desktop/libs/
		cp "$(../hearing/build.sh windows-x64)"/* ../../desktop/libs/
	else
		go build -trimpath -tags=$tags -ldflags="$ldflags" -o ../../desktop/libs/xenon-stdio ./cmd/xenon-stdio
		# GOARCH=arm64, with CGO_ENABLED=1 and an arm64 CC, builds for an arm64 computer from any machine.
		case $(go env GOARCH) in
		arm64) flavour=linux-arm64 ;;
		*) flavour=linux-x64 ;;
		esac
		lib=$(../llama/build.sh $flavour)
		cp "$lib"/llama-server "$lib"/*.so ../../desktop/libs/
		cp "$(../hearing/build.sh $flavour)"/* ../../desktop/libs/
	fi
	;;
*) echo "usage: $0 android|android-store|apple|apple-store|desktop" >&2; exit 2 ;;
esac
