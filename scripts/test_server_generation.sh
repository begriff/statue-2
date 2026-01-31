#!/bin/bash
# test_server_generation.sh - Demonstrates generating and running a converter server
#
# This script shows how to:
# 1. Generate a projected proto with a converter service
# 2. Generate Go server code from the proto + mapping
# 3. Build and run the generated server
# 4. Test it with a client
#
# IMPORTANT: Run this script from the project root directory!

set -e

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PROJECT_ROOT="$(dirname "$SCRIPT_DIR")"
OUTPUT_DIR="$PROJECT_ROOT/output"
SERVER_PORT="${SERVER_PORT:-50052}"

cd "$PROJECT_ROOT"

echo "========================================"
echo "Statue2 Server Generation Demo"
echo "========================================"
echo "Project root: $PROJECT_ROOT"
echo ""

# Step 1: Build the main tool
echo "Step 1: Building statue2..."
go build -o statue2 .
echo "  ✓ Built statue2"
echo ""

# Step 2: Generate proto with service and server code
echo "Step 2: Generating projected proto with converter service..."
./statue2 \
    -input example/example.proto \
    -output "$OUTPUT_DIR/demo_service.proto" \
    -message Person \
    -fields 'id,name,address.street,address.city' \
    -gen-service \
    -service-name PersonProjectorService \
    -gen-server "$OUTPUT_DIR/demo_server.go" \
    -server-package main

echo "  ✓ Generated $OUTPUT_DIR/demo_service.proto"
echo "  ✓ Generated $OUTPUT_DIR/demo_server.go"
echo ""

# Step 3: Show generated proto
echo "Step 3: Generated Proto File:"
echo "----------------------------------------"
cat "$OUTPUT_DIR/demo_service.proto"
echo "----------------------------------------"
echo ""

# Step 4: Build the generated server (from project root to access go.mod!)
echo "Step 4: Building generated server (from project root)..."
go build -o "$OUTPUT_DIR/demo_server" "$OUTPUT_DIR/demo_server.go"
echo "  ✓ Built $OUTPUT_DIR/demo_server"
echo ""

# Step 5: Start the server in background
echo "Step 5: Starting server on port $SERVER_PORT..."
"$OUTPUT_DIR/demo_server" &
SERVER_PID=$!
echo "  ✓ Server started (PID: $SERVER_PID)"

# Give server time to start
sleep 2

# Cleanup function
cleanup() {
    echo ""
    echo "Cleaning up..."
    if [ -n "$SERVER_PID" ]; then
        kill $SERVER_PID 2>/dev/null || true
        echo "  ✓ Server stopped"
    fi
}
trap cleanup EXIT

# Step 6: Test with the Go client
echo ""
echo "Step 6: Testing the server with Go client..."
echo ""

go run "$PROJECT_ROOT/scripts/test_client.go" \
    -server "localhost:$SERVER_PORT" \
    -service "example.PersonProjectorService" || {
    echo "  Go client test failed, trying grpcurl..."
    if command -v grpcurl &> /dev/null; then
        grpcurl -plaintext -d '{
            "id": 123,
            "name": "John Doe",
            "address": {"street": "123 Main St", "city": "San Francisco"}
        }' localhost:$SERVER_PORT example.PersonProjectorService/Convert
    else
        echo "  grpcurl not found. Install with: brew install grpcurl"
    fi
}

echo ""
echo "========================================"
echo "Demo Complete!"
echo "========================================"
echo ""
echo "Generated files:"
echo "  - $OUTPUT_DIR/demo_service.proto  (proto with service definition)"
echo "  - $OUTPUT_DIR/demo_server.go      (Go server implementation)"
echo "  - $OUTPUT_DIR/demo_server         (compiled server binary)"
echo ""
echo "The server converts Person messages to PersonProjected messages,"
echo "extracting only: id, name, address_street, address_city"
