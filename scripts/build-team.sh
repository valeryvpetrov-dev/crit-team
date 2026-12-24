#!/bin/sh
set -eu
CDPATH= cd -P "$(dirname "$0")/.."
if ! command -v go >/dev/null 2>&1; then
    echo "Install Go 1.26+ or extract a Crit Team release and run sh install.sh there." >&2
    exit 1
fi
CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags '-s -w -X main.version=0.25.1-team.10 -X github.com/tomasz-tomczyk/crit/internal/userdirs.appName=crit-team' -o dist/crit-team ./cmd/crit
