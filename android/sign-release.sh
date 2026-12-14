#!/bin/sh
# Signs the release APK with termulaa's private key. signing/lineage rotates it from the old
# public sideload key, so a phone with a sideload-signed build takes this one as an update.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
apks=$here/app/build/outputs/apk/release
in=${1:-$apks/app-release-unsigned.apk}
out=${2:-$apks/app-release.apk}
if [ -n "${KEYKOSH_ROOT:-}" ]; then keys=$KEYKOSH_ROOT/termulaa; else keys=$here/../.keys; fi
key=${TERMULAA_ANDROID_KEY:-$keys/android-release.p12}
if [ -z "${TERMULAA_ANDROID_KEY_PASS:-}" ] && [ -f "$keys/android-release.env" ]; then
  . "$keys/android-release.env"
fi
: "${TERMULAA_ANDROID_KEY_PASS:?set it, or keep android-release.env next to the key}"
export TERMULAA_ANDROID_KEY_PASS
bt=$(ls -d "${ANDROID_HOME:?set ANDROID_HOME}"/build-tools/* | tail -1)

"$bt/zipalign" -f -P 16 4 "$in" "$out.aligned"
"$bt/apksigner" sign \
  --ks "$here/signing/sideload.jks" --ks-key-alias termulaa \
  --ks-pass pass:termulaa-sideload --key-pass pass:termulaa-sideload \
  --next-signer --ks "$key" --ks-key-alias termulaa --ks-pass env:TERMULAA_ANDROID_KEY_PASS \
  --lineage "$here/signing/lineage" --rotation-min-sdk-version 28 \
  --out "$out" "$out.aligned"
rm -f "$out.aligned" "$out.idsig"
"$bt/apksigner" verify --min-sdk-version 28 --print-certs "$out" | grep 'SHA-256'
