#!/bin/sh
# Builds dist/LegoSetTracker.exe on Linux, macOS or Windows (Git Bash). Needs Go.
set -e
cd "$(dirname "$0")"
go run github.com/tc-hib/go-winres@v0.3.3 make --arch amd64 # icon, version and manifest
go vet ./...
go test ./...
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -H windowsgui" -o dist/LegoSetTracker.exe .
echo "Built dist/LegoSetTracker.exe"
