param(
  [switch]$Linux,
  [switch]$SkipInstall
)

$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot -Parent
$go = Get-Command go -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
if (!$go) {
  $profileDir = [Environment]::GetFolderPath('UserProfile')
  $go = Get-ChildItem -Path "$profileDir/go/go*/bin/go.exe" -ErrorAction SilentlyContinue |
    Sort-Object LastWriteTime -Descending | Select-Object -First 1
}
if (!$go) { throw 'Go 1.25+ is required' }
$goExe = if ($go.Source) { $go.Source } else { $go.FullName }
$npm = if ($env:OS -eq 'Windows_NT') { 'npm.cmd' } else { 'npm' }
$previousTarget = $env:GOOS
$previousArch = $env:GOARCH
$previousCGO = $env:CGO_ENABLED

Push-Location -LiteralPath $root
try {
  if (!$SkipInstall) {
    & $npm ci --prefix web --no-fund --no-audit
    if ($LASTEXITCODE -ne 0) { throw 'npm ci failed' }
  }
  & $npm run build --prefix web
  if ($LASTEXITCODE -ne 0) { throw 'Web build failed' }
  $env:CGO_ENABLED = '0'
  $target = 'dist'
  if ($Linux) {
    $env:GOOS = 'linux'
    $env:GOARCH = 'amd64'
    $target = 'dist/linux-amd64'
  }
  $suffix = if ((& $goExe env GOOS) -eq 'windows') { '.exe' } else { '' }
  New-Item -ItemType Directory -Path $target -Force | Out-Null
  & $goExe build -tags=nomsgpack -trimpath -ldflags '-s -w' -o "$target/ikey$suffix" ./cmd/ikey
  if ($LASTEXITCODE -ne 0) { throw 'Server build failed' }
  & $goExe build -trimpath -ldflags '-s -w' -o "$target/ikey-client$suffix" ./cmd/client
  if ($LASTEXITCODE -ne 0) { throw 'Client build failed' }
  Get-Item "$target/ikey$suffix", "$target/ikey-client$suffix" | Select-Object FullName,Length
} finally {
  $env:GOOS = $previousTarget
  $env:GOARCH = $previousArch
  $env:CGO_ENABLED = $previousCGO
  Pop-Location
}
