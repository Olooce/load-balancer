#!/bin/bash
set -e

cd "$(dirname "$0")/.."

echo "Tidying go.mod and go.sum..."
go mod tidy

echo "Downloading dependencies..."
go mod download

echo "All dependencies have been installed."
