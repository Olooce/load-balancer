#!/bin/bash
set -e

cd "$(dirname "$0")/.."

echo "Running tests..."
go test -race ./...
echo "Testing complete."
