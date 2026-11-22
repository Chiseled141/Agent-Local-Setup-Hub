#!/usr/bin/env sh
set -eu

REPO="github.com/Chiseled141/Agent-Local-Setup-Hub"
echo "Installing amb via go install..."
go install "${REPO}/cmd/amb@latest"

echo "Initializing starter config (if missing)..."
amb init

echo "Running amb install --dry-run to preview agent registration..."
amb install --dry-run

echo ""
echo "Next step: run 'amb install' to register amb in your detected agents."
