#!/bin/sh
# Start the portal. Uses sample data (demo) unless a .env with DRIVE_FOLDER_ID exists.
cd "$(dirname "$0")"
if [ ! -f .env ]; then
  echo "No .env found - starting in DEMO mode with sample notes."
  export DEMO_MODE=1
fi
exec go run .
