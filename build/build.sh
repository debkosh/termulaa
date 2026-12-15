#!/bin/bash
# Build script for termulaa
#
# Usage:
#   ./build.sh                      # build termulaa (default)
#   ./build.sh termulaa       # same as above
#   ./build.sh relay          # the relay server
#   ./build.sh 2.0.0                # build with version
#   ./build.sh termulaa 2.0.0 # build with version

FAILED_BUILDS=()

PROJECT_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
DIST_DIR="$PROJECT_ROOT/dist"
README_FILE="$PROJECT_ROOT/resources/dist_readme.md"

usage() {
    echo "Usage: $(basename "$0") [component] [version]"
    echo ""
    echo "Components:"
    echo "  termulaa   Local terminal WebSocket agent (default)"
    echo "  relay      The server machines and phones meet at (docs/hosting.md)"
    echo ""
    echo "Version defaults to 0.1.0"
    echo ""
    echo "Output: dist/<os>/<binary>-<arch>-v<version>"
    exit 0
}

if [[ "$1" == "-h" || "$1" == "--help" ]]; then
    usage
fi

# Parse args: first arg is component (or version if numeric), second is version
COMPONENT="termulaa"
# One source of truth: the VERSION file is what CI releases from, so a local
# build without an explicit version produces the same number.
VERSION="$(tr -d ' \r\n' < "$PROJECT_ROOT/VERSION" 2>/dev/null || echo 0.1.0)"

VERSION_EXPLICIT=0

if [ -n "$1" ]; then
    if [[ "$1" =~ ^[0-9]+\.[0-9]+ ]]; then
        VERSION="$1"
        VERSION_EXPLICIT=1
    else
        COMPONENT="$1"
    fi
fi
if [ -n "$2" ]; then
    VERSION="$2"
    VERSION_EXPLICIT=1
fi

echo "=== termulaa Build ==="
echo "Component: $COMPONENT"
echo "Version:   $VERSION"
echo "Output:    $DIST_DIR"
echo ""

build_one() {
    local CMD_NAME=$1
    local CMD_PATH=$2
    local GOOS=$3
    local GOARCH=$4
    local OUTPUT_NAME="$CMD_NAME-$GOARCH-v$VERSION"

    [ "$GOOS" = "windows" ] && OUTPUT_NAME="$CMD_NAME-$GOARCH-v$VERSION.exe"

    local TARGET_DIR="$DIST_DIR/$GOOS"
    mkdir -p "$TARGET_DIR"

    echo "→ Building $CMD_NAME $GOOS/$GOARCH..."
    cd "$PROJECT_ROOT/src"

    local BUILD_TIME
    BUILD_TIME=$(date -u '+%Y-%m-%dT%H:%M:%SZ')
    local GIT_COMMIT
    GIT_COMMIT=$(git -C "$PROJECT_ROOT" rev-parse --short HEAD 2>/dev/null || echo "unknown")
    # An explicitly requested version wins: CI releases from the VERSION file
    # BEFORE the tag exists, so `git describe` at that point reports the
    # previous tag plus a distance and the binary would lie about itself.
    local EMBED_VERSION
    if [ "$VERSION_EXPLICIT" = 1 ]; then
        EMBED_VERSION="v$VERSION"
    else
        # Built from the VERSION file rather than a request, so the tree is not
        # necessarily the commit that version was released from. Carry the
        # declared version so the binary agrees with its own filename, and mark
        # it as a build rather than the release.
        local SUFFIX=""
        if [ -n "$(git -C "$PROJECT_ROOT" status --porcelain 2>/dev/null)" ]; then
            SUFFIX="-dirty"
        fi
        EMBED_VERSION="v$VERSION-dev+$GIT_COMMIT$SUFFIX"
    fi

    # amarit: stamp the project's amarit.json and version into the binary.
    local AMARIT_PROJECT
    AMARIT_PROJECT="$(base64 < "$PROJECT_ROOT/amarit.json" | tr -d '\n')"

    # Android has no /etc/resolv.conf: only a cgo build, linked by the NDK,
    # asks the system resolver. 16 KB pages need 16 KB-aligned segments.
    local CGO=0 CC_FOR="" EXTLD=""
    if [ "$GOOS" = "android" ]; then
        local NDK="${ANDROID_NDK_HOME:-$(ls -d "$HOME/Library/Android/sdk/ndk/"* 2>/dev/null | tail -1)}"
        CGO=1 CC_FOR="$(ls "$NDK"/toolchains/llvm/prebuilt/*/bin/aarch64-linux-android26-clang | head -1)"
        EXTLD="-extldflags=-Wl,-z,max-page-size=16384"
    fi
    if CGO_ENABLED=$CGO CC=$CC_FOR GOOS="$GOOS" GOARCH="$GOARCH" go build \
        -ldflags "-X main.Version=$EMBED_VERSION -X main.BuildTime=$BUILD_TIME -X main.GitCommit=$GIT_COMMIT -X github.com/sudiptadeb/amarit.stampedProject=$AMARIT_PROJECT -X github.com/sudiptadeb/amarit.stampedVersion=${EMBED_VERSION#v} -s -w $EXTLD" \
        -o "$TARGET_DIR/$OUTPUT_NAME" \
        "$CMD_PATH"; then
        [ "$GOOS" != "windows" ] && chmod +x "$TARGET_DIR/$OUTPUT_NAME"
        echo "  ✓ $CMD_NAME $GOOS/$GOARCH"
    else
        echo "  ✗ $CMD_NAME $GOOS/$GOARCH FAILED"
        FAILED_BUILDS+=("$CMD_NAME-$GOOS-$GOARCH")
    fi
}

# The relay is its own module, so the binary people install has none of its
# database.
build_relay() {
    local GOOS=$1 GOARCH=$2 OUT="$DIST_DIR/$1/termulaa-relay-$2-v$VERSION"
    mkdir -p "$DIST_DIR/$GOOS"
    echo "→ Building termulaa-relay $GOOS/$GOARCH..."
    cd "$PROJECT_ROOT/relay"
    if CGO_ENABLED=0 GOOS=$GOOS GOARCH=$GOARCH go build -trimpath -ldflags "-s -w" -o "$OUT" .; then
        echo "  ✓ termulaa-relay $GOOS/$GOARCH"
    else
        echo "  ✗ termulaa-relay $GOOS/$GOARCH FAILED"
        FAILED_BUILDS+=("termulaa-relay-$GOOS-$GOARCH")
    fi
}

build_all_platforms() {
    local CMD_NAME=$1
    local CMD_PATH=$2
    build_one "$CMD_NAME" "$CMD_PATH" "linux" "amd64"
    build_one "$CMD_NAME" "$CMD_PATH" "linux" "arm64"
    build_one "$CMD_NAME" "$CMD_PATH" "darwin" "amd64"
    build_one "$CMD_NAME" "$CMD_PATH" "darwin" "arm64"
    build_one "$CMD_NAME" "$CMD_PATH" "android" "arm64"
}

rm -rf "$DIST_DIR"
mkdir -p "$DIST_DIR"

if [ -f "$README_FILE" ]; then
    cp "$README_FILE" "$DIST_DIR/README.md"
fi

case "$COMPONENT" in
    termulaa)
        build_all_platforms "termulaa" "./cmd/termulaa"
        ;;
    relay)
        for target in "linux amd64" "linux arm64" "darwin amd64" "darwin arm64"; do
            build_relay ${target% *} ${target#* }
        done
        ;;
    *)
        echo "Unknown component: $COMPONENT"
        usage
        ;;
esac

echo ""
if [ ${#FAILED_BUILDS[@]} -gt 0 ]; then
    echo "⚠️  Build completed with errors:"
    for fb in "${FAILED_BUILDS[@]}"; do
        echo "   - $fb"
    done
    echo ""
    echo "Successful builds available in: $DIST_DIR"
    exit 1
else
    echo "✅ Build complete! Output: $DIST_DIR"
fi
