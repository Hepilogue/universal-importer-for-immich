#!/usr/bin/env bash
# Builds Universal-Importer-for-Immich.exe (Windows x64) from Linux, without CGO, and the
# zip to distribute, with immich-go.exe next to it.
#
# immich-go is built here from its v0.32.0 tag, plus the fixes of patches/
# that upstream has merged but not released yet (immich-go#1391: a file
# already on the server, recognized by Immich during the upload, counted as
# an error and stopped the whole upload; immich-go#1416: a file found twice
# in the upload sent an empty ID, and Immich refused the whole album batch). When a release includes them, set
# IMMICH_GO_VERSION to it: the official exe is then downloaded and checked
# against the release's checksums.txt.
#
# Usage:  ./build.sh
#         IMMICH_GO_VERSION=v0.33.0 ./build.sh
#         OUT_DIR=dist/Universal-Importer-for-Immich-win-x64 ./build.sh
#         APP_VERSION=1.1.0 GITHUB_REPOSITORY=owner/name ./build.sh
# Needs: go, git, patch, curl, unzip, zip, sha256sum.
set -euo pipefail
cd "$(dirname "$0")"
here=$PWD

VER="${IMMICH_GO_VERSION:-v0.32.0}"
OUT="${OUT_DIR:-dist/Universal-Importer-for-Immich-win-x64}"

# 1. immich-go.exe
PATCHED_TAG="v0.32.0"
PATCHED_COMMIT="f7d19fce34acd4884ea2c02fc3025706a060afdf"  # what the tag points to
stamp="$VER"
[[ "$VER" == "$PATCHED_TAG" ]] && stamp="$VER+$(cat patches/*.patch | sha256sum | cut -c1-8)"
mkdir -p bin
if [[ "$(cat bin/immich-go.stamp 2>/dev/null)" != "$stamp" || ! -f bin/immich-go.exe ]]; then
  tmp=$(mktemp -d)
  if [[ "$VER" == "$PATCHED_TAG" ]]; then
    # the source of the tag, checked by its commit, plus our patches
    git -c advice.detachedHead=false clone -q --depth 1 --branch "$VER" https://github.com/simulot/immich-go "$tmp/src"
    [[ "$(git -C "$tmp/src" rev-parse HEAD)" == "$PATCHED_COMMIT" ]] || { echo "immich-go $VER is not commit $PATCHED_COMMIT" >&2; exit 1; }
    for p in patches/*.patch; do patch -s -p1 -d "$tmp/src" < "$p"; done
    (cd "$tmp/src" && go test ./immich/ ./app/upload/ >/dev/null && \
      GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -tags timetzdata \
        -ldflags "-s -w -X github.com/simulot/immich-go/app.Version=${VER#v}-patched -X github.com/simulot/immich-go/app.Commit=$PATCHED_COMMIT" \
        -o "$here/bin/immich-go.exe" .)
    cp "$tmp/src/LICENSE" bin/LICENSE
    echo "immich-go $VER built with $(ls patches/*.patch | wc -l) patch(es)"
  else
    # the official exe, checked against the release's checksums.txt
    base="https://github.com/simulot/immich-go/releases/download/$VER"
    curl -fsSL -o "$tmp/w.zip" "$base/immich-go_Windows_x86_64.zip"
    curl -fsSL -o "$tmp/checksums.txt" "$base/checksums.txt"
    want=$(awk '$2=="immich-go_Windows_x86_64.zip"{print $1}' "$tmp/checksums.txt")
    got=$(sha256sum "$tmp/w.zip" | cut -d' ' -f1)
    [[ -n "$want" && "$want" == "$got" ]] || { echo "Wrong SHA-256 for immich-go $VER" >&2; exit 1; }
    unzip -o -q -j "$tmp/w.zip" immich-go.exe LICENSE -d bin
    echo "immich-go $VER downloaded and verified"
  fi
  printf '%s' "$VER" > bin/immich-go.version
  printf '%s' "$stamp" > bin/immich-go.stamp
  rm -rf "$tmp"
fi

# 2. icon (winres/icon.ico), manifest (common controls v6, DPI), version info
command -v go-winres >/dev/null || go install github.com/tc-hib/go-winres@v0.3.3
PATH="$(go env GOPATH)/bin:$PATH" go-winres make --in winres/winres.json --out rsrc --arch amd64 \
  ${APP_VERSION:+--file-version "${APP_VERSION#v}" --product-version "${APP_VERSION#v}"}

# 3. checks, then the exe
GOOS=windows GOARCH=amd64 go vet ./...
go test ./...
mkdir -p "$OUT"
# The version and the GitHub repository (owner/name) are written into the
# exe for the update check; GitHub Actions sets GITHUB_REPOSITORY by itself.
LDFLAGS="-H windowsgui"
[[ -n "${APP_VERSION:-}" ]] && LDFLAGS+=" -X main.appVersion=${APP_VERSION#v}"
[[ -n "${GITHUB_REPOSITORY:-}" ]] && LDFLAGS+=" -X main.githubRepo=$GITHUB_REPOSITORY"
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 \
  go build -trimpath -ldflags "$LDFLAGS" -o "$OUT/Universal-Importer-for-Immich.exe" .
# immich-go.exe ships next to it (not embedded in the exe: a program that
# drops another one and runs it looks like a virus), with its patches: the
# AGPL asks for the source of what is distributed.
cp bin/immich-go.exe "$OUT/immich-go.exe"
cp bin/LICENSE "$OUT/LICENSE-immich-go.txt"
cp LICENSE "$OUT/LICENSE.txt"
rm -rf "$OUT/immich-go-patches"
[[ "$VER" == "$PATCHED_TAG" ]] && { mkdir -p "$OUT/immich-go-patches"; cp patches/*.patch "$OUT/immich-go-patches/"; }
cp README.md "$OUT/README.md"
cp README.fr.md "$OUT/LISEZMOI.md"
rm -f "$OUT.zip"
(cd "$(dirname "$OUT")" && zip -q -r "$(basename "$OUT").zip" "$(basename "$OUT")")
ls -la "$OUT" "$OUT.zip"
