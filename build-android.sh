#!/bin/bash
# Builds dist/LegoSetTracker.apk on Linux or macOS. Needs Go, a JDK, zip, and:
#   ANDROID_HOME      an Android SDK with platform 29 and build tools 34
#   ANDROID_NDK_HOME  Android NDK r26
#   KEYSTORE          the signing key file; KEYSTORE_PASS holds its password.
#                     Android only installs an update signed with the same key.
#                     Never commit the key.
# The current parts catalogue is downloaded and built in. Set CATALOG to a folder
# made with `go run . -pack FOLDER` to use that one instead.
set -euo pipefail
cd "$(dirname "$0")"
: "${ANDROID_HOME:?}" "${ANDROID_NDK_HOME:?}" "${KEYSTORE:?}" "${KEYSTORE_PASS:?}"
export KEYSTORE_PASS
bt=$ANDROID_HOME/build-tools/34.0.0
jar=$ANDROID_HOME/platforms/android-29/android.jar
cc=$(echo "$ANDROID_NDK_HOME"/toolchains/llvm/prebuilt/*/bin)
mkdir -p dist
w=$(mktemp -d "$PWD/dist/android.XXXXXX")
trap 'rm -rf "$w"' EXIT
mkdir -p "$w/assets" "$w/gen" "$w/classes" "$w/web" "$w/dex"

if [ -n "${CATALOG:-}" ]; then cp -R "$CATALOG" "$w/assets/catalog"; else go run . -pack "$w/assets/catalog"; fi

# Phones that were never updated have an older web component, so newer syntax is
# translated and those files take the place of the originals inside the library.
go run github.com/evanw/esbuild/cmd/esbuild@v0.25.5 --target=chrome74 --charset=utf8 --log-level=warning --outdir="$w/web" \
  web/app.js web/android.js web/style.css
{
  printf '{"Replace":{'
  sep=
  for f in app.js android.js style.css; do printf '%s"%s":"%s"' "$sep" "$PWD/web/$f" "$w/web/$f"; sep=,; done
  printf '}}'
} >"$w/overlay.json"

lib() { # Android's name, Go's name, compiler
  CGO_ENABLED=1 GOOS=android GOARCH=$2 GOARM=7 CC="$cc/$3" go build -buildmode=c-shared -trimpath -overlay "$w/overlay.json" \
    -ldflags "-s -w -extldflags=-Wl,-soname,libcore.so" -o "$w/lib/$1/libcore.so" .
  mv "$w/lib/$1/libcore.h" "$w/"
}
lib arm64-v8a arm64 aarch64-linux-android26-clang
lib armeabi-v7a arm armv7a-linux-androideabi26-clang
name=LegoSetTracker debug=
if [ -n "${EMULATOR:-}" ]; then # a separate file for testing on a PC
  lib x86_64 amd64 x86_64-linux-android26-clang
  name=LegoSetTracker-test debug=--debug-mode
fi

"$bt/aapt2" compile --dir android/res -o "$w/res.zip"
"$bt/aapt2" link -I "$jar" --manifest android/AndroidManifest.xml --java "$w/gen" -A "$w/assets" -0 .bin -0 .gz $debug \
  --version-code "$(($(date +%s) / 3600))" --version-name "$(date -u +%Y.%m.%d)" -o "$w/app.zip" "$w/res.zip"
javac -parameters -nowarn -Xlint:-options -source 8 -target 8 -bootclasspath "$jar:$bt/core-lambda-stubs.jar" -d "$w/classes" $(find android/src "$w/gen" -name '*.java')
"$bt/d8" --release --min-api 26 --lib "$jar" --output "$w/dex" $(find "$w/classes" -name '*.class')
(cd "$w/dex" && zip -q ../app.zip classes.dex)
(cd "$w" && zip -q -r app.zip lib)
"$bt/zipalign" -f 4 "$w/app.zip" "$w/aligned.apk"
"$bt/apksigner" sign --ks "$KEYSTORE" --ks-pass env:KEYSTORE_PASS --out "$w/signed.apk" "$w/aligned.apk"
if "$bt/aapt2" dump permissions "$w/signed.apk" | grep -q uses-permission; then echo "The app must not have permissions" >&2; exit 1; fi
mv "$w/signed.apk" "dist/$name.apk"

echo "Built dist/$name.apk"
