# Downloads the pinned models only to the isolated build cache.
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'build-paths.ps1')
$state = Enter-StoolsBuildEnvironment
$previous = @{}
foreach ($name in 'GOROOT','CGO_ENABLED','STOOLS_OCR_INSTALL_TEST','STOOLS_OCR_TEST_MODE','STOOLS_OCR_TEST_DIR') {
  $previous[$name] = [Environment]::GetEnvironmentVariable($name, 'Process')
}
Push-Location $script:StoolsProjectRoot
try {
  $launcher = Get-Command go1.27.3 -ErrorAction SilentlyContinue
  if (!$launcher) { $launcher = Get-Command go }
  $env:GOROOT = (& $launcher.Source env GOROOT).Trim()
  $go = Join-Path $env:GOROOT 'bin/go.exe'
  if ((& $go env GOVERSION) -ne 'go1.27.3') { throw 'Go 1.27.3 required' }
  $env:CGO_ENABLED = '0'
  $env:STOOLS_OCR_INSTALL_TEST = '1'
  & $go test ./internal/ocr -run '^TestInstalledWorker$' -count=1 -timeout=6m -v
  if ($LASTEXITCODE -ne 0) { throw 'OCR component or worker test failed' }
  $env:STOOLS_OCR_TEST_DIR = Resolve-StoolsBuildPath (Join-Path $env:LOCALAPPDATA 'STools/ocr/v6-1')
  foreach ($mode in 'tiny','small') {
    $env:STOOLS_OCR_TEST_MODE = $mode
    Write-Output "PP-OCRv6 $mode"
    & $go test ./internal/ocr -run '^TestLocalModel$' -count=1 -v
    if ($LASTEXITCODE -ne 0) { throw 'OCR benchmark failed' }
  }
} finally {
  Pop-Location
  foreach ($name in $previous.Keys) { [Environment]::SetEnvironmentVariable($name, $previous[$name], 'Process') }
  Exit-StoolsBuildEnvironment $state
}
