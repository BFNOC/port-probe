#!/bin/bash
set -e

VERSION="${VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo "dev")}"
GIT_COMMIT="${GIT_COMMIT:-$(git rev-parse --short HEAD 2>/dev/null || echo "unknown")}"
BUILD_TIME=$(date -u '+%Y-%m-%dT%H:%M:%SZ')

LDFLAGS="-s -w \
  -X github.com/chaos/port-probe/internal/version.Version=${VERSION} \
  -X github.com/chaos/port-probe/internal/version.GitCommit=${GIT_COMMIT} \
  -X github.com/chaos/port-probe/internal/version.BuildTime=${BUILD_TIME}"

OUTPUT_DIR="dist"
rm -rf "${OUTPUT_DIR}"
mkdir -p "${OUTPUT_DIR}"

TARGETS=(
  "darwin/arm64"
  "linux/amd64"
  "windows/amd64"
)

BINARIES=("server" "client")

for target in "${TARGETS[@]}"; do
  GOOS="${target%/*}"
  GOARCH="${target#*/}"
  suffix=""
  if [ "$GOOS" = "windows" ]; then
    suffix=".exe"
  fi

  for bin in "${BINARIES[@]}"; do
    output="${OUTPUT_DIR}/port-probe-${bin}-${GOOS}-${GOARCH}${suffix}"
    echo "Building ${output}..."
    CGO_ENABLED=0 GOOS="${GOOS}" GOARCH="${GOARCH}" \
      go build -ldflags "${LDFLAGS}" -o "${output}" "./cmd/${bin}"
  done
done

echo ""
echo "Build complete:"
ls -lh "${OUTPUT_DIR}/"
