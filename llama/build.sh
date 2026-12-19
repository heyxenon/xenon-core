#!/bin/sh
# Builds llama.cpp's llama-server as its release does, with patches/*.patch on
# top, and patches/<flavour>/*.patch for that flavour alone, for one of
# xenon's devices, and prints the folder that
# holds it and its libraries: "android" for every phone, in the Snapdragon
# toolchain image, which has the Hexagon SDK: each CPU variant, the best of
# which llama.cpp picks at start, and the Hexagon NPU where a phone has one;
# "macos-arm64" on a Mac with Metal; "linux-x64" and "windows-x64" in docker,
# CPU and Vulkan in one; "linux-arm64" in docker, CPU only; "ios" on a Mac: llama.xcframework, for the phone and
# its simulator, with the server compiled in (iOS runs no child processes)
# and started by llama_server_c on a thread of the app, see patches/ios.
# Each build is kept in the cache by its release, this script and its patches,
# so a machine builds a flavour once. README.md has the rest.
set -eu
LLAMA=b12977
LLAMA_COMMIT=1579b02545274244eb159d204218d8dfab37baf0
IMAGE=ghcr.io/snapdragon-toolchain/arm64-android@sha256:e39e5e9c0957550a92c0de756b7556d81196c7c7f7328ed80de252bfb4878adf
UBUNTU=ubuntu:22.04@sha256:b000e69a50ff940390233025e7a337fb8469b509e2334fa4d018ac30f3e18cdb
MINGW=mstorsjo/llvm-mingw:20261104@sha256:b2a697af8fc50c5cc56011143453d02168ccfcff635d12ca76a1c363f5f6b0c6
IOS_MIN=17.0
usage="usage: $0 android|macos-arm64|linux-x64|linux-arm64|windows-x64|ios"
flavour=${1:?$usage}
here=$(cd "$(dirname "$0")" && pwd)
patches() {
	for p in "$here"/patches/*.patch "$here/patches/$flavour"/*.patch; do
		[ -f "$p" ] && echo "$p"
	done
}
patch=$({ cat "$here/build.sh"; patches | while read -r p; do cat "$p"; done; } | shasum -a 256 | cut -c1-12)
out=${XENON_LLAMA_CACHE:-${XDG_CACHE_HOME:-$HOME/.cache}/xenon-llama}/$LLAMA-$patch/$flavour
if [ -f "$out/LICENSE" ]; then
	echo "$out"
	exit 0
fi
# The server without its web page, which xenon doesn't show, nor HTTPS: xenon
# downloads the models itself.
server="-DCMAKE_BUILD_TYPE=Release -DCMAKE_PLATFORM_NO_VERSIONED_SONAME=ON -DCMAKE_BUILD_WITH_INSTALL_RPATH=ON
	-DLLAMA_BUILD_SERVER=ON -DLLAMA_BUILD_UI=OFF -DLLAMA_USE_PREBUILT_UI=OFF -DLLAMA_OPENSSL=OFF
	-DLLAMA_BUILD_EXAMPLES=OFF -DLLAMA_BUILD_TESTS=OFF -DLLAMA_BUILD_APP=OFF"
every_cpu="-DGGML_BACKEND_DL=ON -DGGML_NATIVE=OFF -DGGML_CPU_ALL_VARIANTS=ON"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

git -c advice.detachedHead=false clone -q --depth 1 --branch "$LLAMA" https://github.com/ggml-org/llama.cpp "$tmp/src"
[ "$(git -C "$tmp/src" rev-parse HEAD)" = "$LLAMA_COMMIT" ] || { echo "$LLAMA isn't $LLAMA_COMMIT any more." >&2; exit 1; }
patches | while read -r p; do git -C "$tmp/src" apply "$p"; done
mkdir -p "$tmp/llama-$LLAMA"

case $flavour in
android)
	# The NPU's own libraries (libggml-htp-*) run on its DSP and aren't stripped;
	# they are built with everything else, not as part of llama-server. CMake
	# leaves rpaths out on Android, so $ORIGIN goes to the linker itself.
	docker run --rm --platform linux/amd64 --user "$(id -u):$(id -g)" --cpus "${JOBS:-2}" -v "$tmp:/w" -w /w "$IMAGE" sh -euc '
		cmake -S src -B build -G Ninja $1 -DCMAKE_TOOLCHAIN_FILE="$ANDROID_NDK_ROOT/build/cmake/android.toolchain.cmake" \
			-DANDROID_ABI=arm64-v8a -DANDROID_PLATFORM=android-28 -DGGML_OPENMP=OFF \
			-DCMAKE_EXE_LINKER_FLAGS="-Wl,-rpath,\\\$ORIGIN" -DCMAKE_SHARED_LINKER_FLAGS="-Wl,-rpath,\\\$ORIGIN" \
			-DGGML_OPENCL=OFF -DGGML_HEXAGON=ON -DPREBUILT_LIB_DIR=android_aarch64 \
			-DHEXAGON_SDK_ROOT="$HEXAGON_SDK_ROOT" -DHEXAGON_TOOLS_ROOT="$HEXAGON_TOOLS_ROOT" > /dev/null
		nice -n 19 cmake --build build -j "$2" > /dev/null
		cmake --install build --prefix pkg > /dev/null
		strip=$(ls -d "$ANDROID_NDK_ROOT"/toolchains/llvm/prebuilt/*/bin/llvm-strip)
		for f in pkg/bin/llama-server $(find pkg -name "*.so"); do
			case $(basename "$f") in
			libggml-htp-*) cp "$f" "llama-$3/" ;;
			libllama-server-impl.so) "$strip" --strip-unneeded -o "llama-$3/$(basename "$f")" "$f" ;;
			libllama-*-impl.so) ;;
			*) "$strip" --strip-unneeded -o "llama-$3/$(basename "$f")" "$f" ;;
			esac
		done
	' sh "$server $every_cpu" "${JOBS:-2}" "$LLAMA"
	;;
macos-arm64)
	# shellcheck disable=SC2086 # $server is a list of cmake options
	cmake -S "$tmp/src" -B "$tmp/build" $server -DCMAKE_INSTALL_RPATH=@loader_path \
		-DGGML_NATIVE=OFF -DGGML_METAL_EMBED_LIBRARY=ON -DCMAKE_OSX_DEPLOYMENT_TARGET=13.3 > /dev/null
	nice -n 19 cmake --build "$tmp/build" --target llama-server -j "${JOBS:-2}" > /dev/null
	cp "$tmp"/build/bin/llama-server "$tmp"/build/bin/*.dylib "$tmp/llama-$LLAMA/"
	;;
linux-x64)
	docker run --rm --platform linux/amd64 --cpus "${JOBS:-2}" -v "$tmp:/w" -w /w "$UBUNTU" sh -euc '
		export DEBIAN_FRONTEND=noninteractive
		apt-get update -qq && apt-get install -qqy build-essential cmake wget gnupg > /dev/null
		wget -qO- https://packages.lunarg.com/lunarg-signing-key-pub.asc | apt-key add - 2> /dev/null
		wget -qO /etc/apt/sources.list.d/lunarg-vulkan-jammy.list https://packages.lunarg.com/vulkan/lunarg-vulkan-jammy.list
		apt-get update -qq && apt-get install -qqy libvulkan-dev vulkan-headers shaderc spirv-headers > /dev/null
		cmake -S src -B /tmp/build $1 -DCMAKE_INSTALL_RPATH="\$ORIGIN" -DGGML_VULKAN=ON > /dev/null
		nice -n 19 cmake --build /tmp/build --target llama-server -j "$2" > /dev/null
		cp /tmp/build/bin/llama-server /tmp/build/bin/*.so "llama-$3/"
		chown -R "$4" "llama-$3"
	' sh "$server $every_cpu" "${JOBS:-2}" "$LLAMA" "$(id -u):$(id -g)"
	;;
linux-arm64)
	# Ubuntu 22.04's gcc 11 rejects the armv9.2 (SME) CPU variant's -march; its clang 15 takes it.
	# OpenMP stays off, as clang's libomp isn't on the computers xenon runs on.
	docker run --rm --platform linux/arm64 --cpus "${JOBS:-2}" -v "$tmp:/w" -w /w "$UBUNTU" sh -euc '
		export DEBIAN_FRONTEND=noninteractive
		apt-get update -qq && apt-get install -qqy build-essential cmake clang-15 > /dev/null
		cmake -S src -B /tmp/build $1 -DCMAKE_C_COMPILER=clang-15 -DCMAKE_CXX_COMPILER=clang++-15 -DGGML_OPENMP=OFF \
			-DCMAKE_INSTALL_RPATH="\$ORIGIN" > /dev/null
		nice -n 19 cmake --build /tmp/build --target llama-server -j "$2" > /dev/null
		cp /tmp/build/bin/llama-server /tmp/build/bin/*.so "llama-$3/"
		chown -R "$4" "llama-$3"
	' sh "$server $every_cpu" "${JOBS:-2}" "$LLAMA" "$(id -u):$(id -g)"
	;;
windows-x64)
	docker run --rm --cpus "${JOBS:-2}" -v "$tmp:/w" -w /w "$MINGW" sh -euc '
		export DEBIAN_FRONTEND=noninteractive
		apt-get update -qq && apt-get install -qqy glslc libvulkan-dev spirv-headers > /dev/null
		cd /tmp
		mkdir inc && cp -r /usr/include/vulkan /usr/include/vk_video /usr/include/spirv inc/
		{ echo "LIBRARY vulkan-1.dll"; echo EXPORTS; grep -ho "VKAPI_CALL vk[A-Za-z0-9]*" inc/vulkan/vulkan_core.h | cut -d" " -f2 | sort -u; } > vulkan-1.def
		llvm-dlltool -m i386:x86-64 -d vulkan-1.def -l libvulkan-1.a
		echo "set(CMAKE_SHARED_LIBRARY_PREFIX \"\")" > no-lib-prefix.cmake
		cmake -S /w/src -B build $1 -DCMAKE_SYSTEM_NAME=Windows -DCMAKE_SYSTEM_PROCESSOR=x86_64 -DCMAKE_C_COMPILER=x86_64-w64-mingw32-clang \
			-DCMAKE_CXX_COMPILER=x86_64-w64-mingw32-clang++ -DCMAKE_RC_COMPILER=x86_64-w64-mingw32-windres \
			-DBUILD_SHARED_LIBS=ON -DCMAKE_PROJECT_INCLUDE=/tmp/no-lib-prefix.cmake -DCMAKE_SHARED_LINKER_FLAGS=-static \
			-DCMAKE_MODULE_LINKER_FLAGS=-static -DCMAKE_EXE_LINKER_FLAGS=-static -DGGML_OPENMP=OFF -DGGML_VULKAN=ON \
			-DCMAKE_C_FLAGS=-D_WIN32_WINNT=0x0A00 -DCMAKE_CXX_FLAGS=-D_WIN32_WINNT=0x0A00 \
			-DVulkan_INCLUDE_DIR=/tmp/inc -DVulkan_LIBRARY=/tmp/libvulkan-1.a -DVulkan_GLSLC_EXECUTABLE=/usr/bin/glslc \
			-DGGML_VULKAN_SPIRV_INCLUDE_DIR=/tmp/inc > /dev/null
		nice -n 19 cmake --build build --target llama-server -j "$2" > /dev/null
		cp build/bin/llama-server.exe build/bin/*.dll "/w/llama-$3/"
		chown -R "$4" "/w/llama-$3"
	' sh "$server $every_cpu" "${JOBS:-2}" "$LLAMA" "$(id -u):$(id -g)"
	;;
ios)
	# One dynamic framework per SDK: every static library llama-server is made
	# of, folded into one, which Swift imports as "llama".
	frameworks=
	for sdk in iphoneos iphonesimulator; do
		build=$tmp/$sdk
		# shellcheck disable=SC2086 # $server is a list of cmake options
		cmake -S "$tmp/src" -B "$build" $server -DBUILD_SHARED_LIBS=OFF -DCMAKE_SYSTEM_NAME=iOS -DCMAKE_MACOSX_BUNDLE=OFF \
			-DCMAKE_OSX_SYSROOT=$sdk -DCMAKE_OSX_ARCHITECTURES=arm64 -DCMAKE_OSX_DEPLOYMENT_TARGET=$IOS_MIN \
			-DGGML_NATIVE=OFF -DGGML_OPENMP=OFF -DGGML_METAL_EMBED_LIBRARY=ON > /dev/null
		nice -n 19 cmake --build "$build" --target llama-server-impl -j "${JOBS:-2}" > /dev/null
		fw=$build/llama.framework
		mkdir -p "$fw/Headers" "$fw/Modules"
		printf '#pragma once\n#ifdef __cplusplus\nextern "C" {\n#endif\nint llama_server_c(int argc, char ** argv);\nvoid llama_server_terminate_port_c(int port);\n#ifdef __cplusplus\n}\n#endif\n' > "$fw/Headers/llama-server.h"
		printf 'framework module llama {\n    umbrella header "llama-server.h"\n    export *\n}\n' > "$fw/Modules/module.modulemap"
		platform=iPhoneOS
		[ $sdk = iphonesimulator ] && platform=iPhoneSimulator
		cat > "$fw/Info.plist" <<-EOF
		<?xml version="1.0" encoding="UTF-8"?>
		<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
		<plist version="1.0"><dict>
		<key>CFBundleExecutable</key><string>llama</string>
		<key>CFBundleIdentifier</key><string>org.ggml.llama</string>
		<key>CFBundleInfoDictionaryVersion</key><string>6.0</string>
		<key>CFBundleName</key><string>llama</string>
		<key>CFBundlePackageType</key><string>FMWK</string>
		<key>CFBundleShortVersionString</key><string>1.0</string>
		<key>CFBundleVersion</key><string>1</string>
		<key>MinimumOSVersion</key><string>$IOS_MIN</string>
		<key>CFBundleSupportedPlatforms</key><array><string>$platform</string></array>
		</dict></plist>
		EOF
		find "$build" -name "*.a" -exec xcrun libtool -static -o "$build/all.a" {} + 2> /dev/null
		xcrun -sdk $sdk clang++ -dynamiclib -arch arm64 -target "arm64-apple-ios$IOS_MIN$([ "$sdk" = iphonesimulator ] && echo -simulator)" \
			-Wl,-force_load,"$build/all.a" -framework Foundation -framework Metal -framework Accelerate \
			-install_name @rpath/llama.framework/llama -o "$fw/llama"
		xcrun strip -x "$fw/llama"
		frameworks="$frameworks -framework $fw"
	done
	# shellcheck disable=SC2086 # $frameworks is a list of arguments
	xcrun xcodebuild -create-xcframework $frameworks -output "$tmp/llama-$LLAMA/llama.xcframework" > /dev/null
	;;
*) echo "$usage" >&2; exit 2 ;;
esac

cp "$tmp/src/LICENSE" "$tmp/llama-$LLAMA/"
mkdir -p "$(dirname "$out")"
rm -rf "$out"
mv "$tmp/llama-$LLAMA" "$out"
echo "$out"
