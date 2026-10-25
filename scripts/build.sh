#!/bin/bash
set -e

cd "$(dirname "$0")/.."

echo "Building Load Balancer..."
mkdir -p bin
go build -o bin/load-balancer ./cmd/load-balancer
echo "Build complete: bin/load-balancer"
