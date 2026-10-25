#!/bin/bash

# Run from the project root so the default config path resolves
cd "$(dirname "$(realpath "$0")")/.."

# Stop all child processes on exit
trap 'kill $(jobs -p) 2>/dev/null' EXIT

# Start the example servers
echo "Starting Server 1..."
go run ./examples/server1 &

echo "Starting Server 2..."
go run ./examples/server2 &

# Start the load balancer
echo "Starting Load Balancer..."
go run ./cmd/load-balancer "$@" &

# Wait until interrupted or a process exits
wait -n
