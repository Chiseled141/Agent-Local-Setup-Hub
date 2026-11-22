$ErrorActionPreference = "Stop"

$Repo = "github.com/Chiseled141/Agent-Local-Setup-Hub"
Write-Host "Installing amb via go install..."
go install "$Repo/cmd/amb@latest"

Write-Host "Initializing starter config (if missing)..."
amb init

Write-Host "Running amb install --dry-run to preview agent registration..."
amb install --dry-run

Write-Host ""
Write-Host "Next step: run 'amb install' to register amb in your detected agents."
