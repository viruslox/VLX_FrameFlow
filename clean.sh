#!/bin/bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$SCRIPT_DIR"

echo "Cleaning VLX_FrameFlow build artifacts and caches..."

# Remove main build directories and stray binaries
rm -rf build/ bin/ mlvpn_src/
rm -f frontend VLX_FrameFlow VLX_FrameFlow_SRV vlx_frontend deploy

# Remove frontend artifacts
rm -rf frontend_app/node_modules/ frontend_app/dist/ frontend_app/.svelte-kit/ node_modules/ internal/ui/dist/

# Clean common IDE / temporary files
find . \( -name "*.test" -o -name "*.out" -o -name "*.swp" -o -name "*~" -o -name ".DS_Store" -o -name ".goutputstream-*" \) -type f -delete 2>/dev/null || true

echo "Clean complete."
