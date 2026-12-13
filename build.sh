#!/usr/bin/env bash
# Builds everything locally: the library and the pages (web/), then one Go
# binary that serves them with the synthetic feed. No keys, no network.
#
#   ./build.sh
#   DATA_DIR=./data ./build/charts     # then open http://127.0.0.1:8080
#
# With TWELVE_DATA_API_KEY and TD_SYMBOLS set the server also connects to
# Twelve Data; without them it never does.
set -euo pipefail
cd "$(dirname "$0")"

(cd web && { [ -d node_modules ] || npm ci; } && npm run build)

# go:embed cannot reach outside its package, so the page build is copied in.
dist=server/internal/web/dist
find "$dist" -mindepth 1 ! -name .gitkeep -delete 2>/dev/null || mkdir -p "$dist"
cp -R web/dist/. "$dist/"

mkdir -p build
(cd server && CGO_ENABLED=0 go build -trimpath -o ../build/charts ./cmd/server)
echo "built build/charts: run  DATA_DIR=./data ./build/charts  and open http://127.0.0.1:8080"
