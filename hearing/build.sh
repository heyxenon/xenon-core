#!/bin/sh
# Gets the libraries xenon hears with, sherpa-onnx and the ONNX Runtime it
# runs on, for one of xenon's devices, and prints the folder that holds them.
# Every app ships them, as it ships llama-server, and Go opens them from
# there. "android", "macos-arm64", "linux-x64", "linux-arm64" and "windows-x64" come from
# sherpa-onnx's release, built on ONNX Runtime 1.28.2; "ios" builds them on a
# Mac as SherpaOnnxC.xcframework and onnxruntime.xcframework, with
# sherpa-onnx's own build-ios-shared.sh, as its release has no iOS build this
# new. Each is kept in the cache, so a machine gets a flavour once.
set -eu
SHERPA=2.0.3
ORT=1.28.2
usage="usage: $0 android|macos-arm64|linux-x64|linux-arm64|windows-x64|ios"
flavour=${1:?$usage}
out=${XDG_CACHE_HOME:-$HOME/.cache}/xenon-hearing/$SHERPA/$flavour
if [ -d "$out" ]; then
	echo "$out"
	exit 0
fi
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
release=https://github.com/k2-fsa/sherpa-onnx/releases/download/v$SHERPA/sherpa-onnx-v$SHERPA
fetch() {
	curl -fsSL -o "$tmp/$2" "$1"
	echo "$3  $tmp/$2" | shasum -a 256 -c - >&2
}
# libs copies the two libraries out of a release's lib folder.
libs() {
	mkdir -p "$tmp/out"
	for f in "$1"/*onnxruntime* "$1"/*sherpa-onnx-c-api*; do
		case $f in *.lib) ;; *) cp "$f" "$tmp/out/" ;; esac
	done
}

case $flavour in
android)
	fetch "$release-android.tar.bz2" sherpa.tar.bz2 2a30b222abae6d5cf544df4a1c27944279449c25dbb9c755097189cb45db1df0
	tar -xjf "$tmp/sherpa.tar.bz2" -C "$tmp" ./jniLibs/arm64-v8a/libsherpa-onnx-c-api.so ./jniLibs/arm64-v8a/libonnxruntime.so
	libs "$tmp/jniLibs/arm64-v8a"
	;;
macos-arm64 | linux-x64 | linux-arm64 | windows-x64)
	case $flavour in
	macos-arm64) name=osx-arm64-shared-lib sum=632ea83f617d9995f01a889cc61f19579e64b0964f67e84a3526a94a049d0c70 ;;
	linux-x64) name=linux-x64-shared-lib sum=898e710a00ae0ed64e82d8696f65e40969e18c65e664b41fa80c52c4d865bd33 ;;
	linux-arm64) name=linux-aarch64-shared-cpu-lib sum=e67c22b1d06a20cd5e1577d14be2d80d9be7cf555dc0732b9af3dbc37843a5dc ;;
	windows-x64) name=win-x64-shared-MD-Release-lib sum=4c5f21e6c72ae45cb66138bfe953f573413461a2d45553baf7843f3bec1db288 ;;
	esac
	fetch "$release-$name.tar.bz2" sherpa.tar.bz2 "$sum"
	tar -xjf "$tmp/sherpa.tar.bz2" -C "$tmp"
	libs "$tmp/sherpa-onnx-v$SHERPA-$name/lib"
	;;
ios)
	fetch "https://github.com/k2-fsa/sherpa-onnx/archive/refs/tags/v$SHERPA.tar.gz" sherpa.tar.gz 40e2ded061e16eda9750a49d1dee78ba308d5c37fc544108d8a660611d3b4c8d
	tar -xzf "$tmp/sherpa.tar.gz" -C "$tmp"
	src=$tmp/sherpa-onnx-$SHERPA
	runtime=$src/build-ios-shared/ios-onnxruntime
	mkdir -p "$runtime/$ORT"
	fetch "https://github.com/csukuangfj/onnxruntime-libs/releases/download/v$ORT/onnxruntime-ios-shared-xcframework-$ORT.xcframework.zip" ort.zip d955b44322de53cc0be60e4939c89e46c2ba9dc0e9eef7f25ec8c73427ac6546
	unzip -q "$tmp/ort.zip" -d "$runtime/$ORT"
	ln -s "$ORT/onnxruntime.xcframework" "$runtime/onnxruntime.xcframework"
	(cd "$src" && SHERPA_ONNX_ONNXRUNTIME_VERSION=$ORT ./build-ios-shared.sh) >&2
	mkdir -p "$tmp/out"
	mv "$src/build-ios-shared/sherpa-onnx.xcframework" "$tmp/out/SherpaOnnxC.xcframework"
	mv "$runtime/$ORT/onnxruntime.xcframework" "$tmp/out/"
	;;
*)
	echo "$usage" >&2
	exit 2
	;;
esac
mkdir -p "$(dirname "$out")"
mv "$tmp/out" "$out"
echo "$out"
