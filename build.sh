#!/bin/bash
set -e

echo "=== Building Token Pulse ==="

# Step 1: Build frontend
echo "[1/3] Building frontend..."
cd web
npm install
npm run build
cd ..

# Step 2: Verify frontend dist exists
if [ ! -d "web/dist" ]; then
    echo "ERROR: Frontend build failed (web/dist not found)"
    exit 1
fi

# Step 3: Build Go binary with embedded frontend (embed_web build tag)
echo "[2/3] Building Go binary..."
mkdir -p bin
go mod tidy
go build -tags embed_web -o bin/token-pulse .

# Step 4: Verify binary
if [ ! -f "bin/token-pulse" ]; then
    echo "ERROR: Go build failed (bin/token-pulse binary not found)"
    exit 1
fi

echo "[3/3] Build complete!"
echo ""
echo "Binary: ./bin/token-pulse"
echo "Usage:  ./bin/token-pulse --port 8081 --data ./data"
echo ""
ls -lh bin/token-pulse
