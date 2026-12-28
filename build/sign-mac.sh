#!/bin/bash
# Signs termulaa's Mac binaries with the project's key, so that macOS takes every
# release for the same program and keeps the permissions it was given.
#
#   build/sign-mac.sh <file>...
#
# The key, mac-release-signing.pem (certificate then key, PEM), is read from
# $KEYKOSH_ROOT/termulaa when KEYKOSH_ROOT is set, else from .keys/ in this repo.
# TERMULAA_MAC_KEY names another file (CI's). It is self-signed, which Apple's
# codesign refuses to sign with, so rcodesign does it, on Linux too.
#
# mac-requirement.bin is what macOS checks a permission against: the identifier
# below, signed by this key. Made on a Mac with csreq, which Linux has not:
#   echo 'identifier "io.github.debkosh.termulaa" and certificate leaf = H"<SHA-1>"' | csreq -r- -b build/mac-requirement.bin
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
KEYS=${KEYKOSH_ROOT:+$KEYKOSH_ROOT/termulaa}
KEY=${TERMULAA_MAC_KEY:-${KEYS:-$ROOT/.keys}/mac-release-signing.pem}
if [ ! -s "$KEY" ]; then
    echo "no signing key at $KEY${KEYKOSH_ROOT:+; run keykosh unlock}" >&2
    exit 1
fi

RCODESIGN=$(command -v rcodesign || echo "$ROOT/.tmp/rcodesign")
if [ ! -x "$RCODESIGN" ]; then
    case "$(uname -s) $(uname -m)" in
        Darwin*) target=macos-universal ;;
        "Linux x86_64") target=x86_64-unknown-linux-musl ;;
        *) echo "install rcodesign to sign here" >&2; exit 1 ;;
    esac
    url=https://github.com/indygreg/apple-platform-rs/releases/download/apple-codesign%2F0.29.0/apple-codesign-0.29.0-$target.tar.gz
    work=$(mktemp -d)
    trap 'rm -rf "$work"' EXIT
    curl -fsSL -o "$work/r.tar.gz" "$url"
    want=$(curl -fsSL "$url.sha256" | cut -d' ' -f1)
    [ "$(shasum -a 256 "$work/r.tar.gz" | cut -d' ' -f1)" = "$want" ] || { echo "rcodesign: wrong checksum" >&2; exit 1; }
    tar xzf "$work/r.tar.gz" -C "$work"
    mkdir -p "$ROOT/.tmp"
    install -m 755 "$(find "$work" -type f -name rcodesign | head -1)" "$RCODESIGN"
fi

for f in "$@"; do
    "$RCODESIGN" sign --pem-file "$KEY" --timestamp-url none --binary-identifier io.github.debkosh.termulaa \
        --code-requirements-path "$ROOT/build/mac-requirement.bin" "$f" > /dev/null
    info=$("$RCODESIGN" print-signature-info "$f")
    grep -q 'CN=termulaa release' <<< "$info" || { echo "$f is not signed with the project's key" >&2; exit 1; }
    echo "signed $f"
done
