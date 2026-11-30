param(
  [ValidateSet('dev', 'check', 'test', 'build', 'doctor', 'fmt', 'preview', 'cross', 'race', 'native-smoke', 'recorder-smoke', 'recorder-soak')]
  [string]$Command = 'dev',
  [string]$Platform = 'windows/amd64',
  [string]$Output = '',
  [switch]$Installer,
  [ValidateRange(30,600)]
  [int]$RecordingSeconds = 120
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest

function Invoke-Go {
  & $script:GoBinary @args
  if ($LASTEXITCODE -ne 0) { throw "Go command failed with exit code $LASTEXITCODE" }
}

function Get-GoFiles {
  $packageDirs = Invoke-Go list -f '{{.Dir}}' ./...
  @($packageDirs | ForEach-Object { Get-ChildItem -LiteralPath $_ -Filter '*.go' -File | Select-Object -ExpandProperty FullName })
}

function Build-Recorder([string]$Target) {
  if ($Target -ne 'windows/amd64') { return }
  $helperDir = Join-Path $projectRoot 'resources/windows-amd64/bin'
  New-Item -ItemType Directory -Force -Path $helperDir | Out-Null
  Invoke-Go build -trimpath -o (Join-Path $helperDir 'stools-recorder.exe') ./cmd/stools-recorder
}

$projectRoot = Split-Path -Parent $PSScriptRoot
$launcher = Get-Command go1.27.3 -ErrorAction Stop
$sdkRoot = (& $launcher.Source env GOROOT).Trim()
$script:GoBinary = Join-Path $sdkRoot 'bin/go.exe'
$savedPath, $savedToolchain, $savedCgo = $env:PATH, $env:GOTOOLCHAIN, $env:CGO_ENABLED
$savedGoos, $savedGoarch = $env:GOOS, $env:GOARCH
$savedGoroot = $env:GOROOT
$savedTmp = $env:TMP
Push-Location -LiteralPath $projectRoot
try {
  # MyGo starts its own `go` processes; pin those to the same SDK too.
  $env:PATH = "$(Join-Path $sdkRoot 'bin');$savedPath"
  $env:GOTOOLCHAIN = 'local'
  $env:GOROOT = $sdkRoot
  $env:CGO_ENABLED = '0'
  $env:GOOS = 'windows'
  $env:GOARCH = 'amd64'
  $artifactsRoot = Join-Path $projectRoot 'artifacts'
  $env:TMP = Join-Path $artifactsRoot '_tmp'
  New-Item -ItemType Directory -Force -Path $env:TMP | Out-Null
  # Keep generated Go compiler files out of the root module's ./... traversal.
  $artifactModule = Join-Path $artifactsRoot 'go.mod'
  if (-not (Test-Path -LiteralPath $artifactModule)) {
    $moduleText = @('module stools.local/artifacts', '', 'go 1.27.3', '') -join [Environment]::NewLine
    [IO.File]::WriteAllText($artifactModule, $moduleText, [Text.UTF8Encoding]::new($false))
  }
  $actual = (& $script:GoBinary env GOVERSION).Trim()
  if ($actual -ne 'go1.27.3') { throw "Expected go1.27.3, found $actual" }
  switch ($Command) {
    'dev' { Build-Recorder 'windows/amd64'; Invoke-Go tool mygo dev }
    'doctor' { Invoke-Go tool mygo doctor }
    'fmt' { & (Join-Path $sdkRoot 'bin/gofmt.exe') -w @(Get-GoFiles); if ($LASTEXITCODE -ne 0) { throw 'gofmt failed' } }
    'test' { Invoke-Go test ./... }
    'check' {
      $goFiles = @(Get-GoFiles)
      $unformatted = & (Join-Path $sdkRoot 'bin/gofmt.exe') -l @goFiles
      if ($LASTEXITCODE -ne 0 -or $unformatted) { throw "Run scripts/stools.ps1 fmt: $unformatted" }
      Invoke-Go vet ./...
      Invoke-Go tool mygo vet .
      Invoke-Go test ./...
      Invoke-Go build ./...
    }
    'build' {
      Build-Recorder $Platform
      $buildArguments = @('tool', 'mygo', 'build', '-platform', $Platform)
      if (-not $Installer) { $buildArguments += '-skip-installer' }
      if ($Output) { $buildArguments += @('-o', $Output) }
      Invoke-Go @buildArguments
    }
    'preview' {
      $savedPreview = $env:STOOLS_PREVIEW_DIR
      $env:STOOLS_PREVIEW_DIR = Join-Path $projectRoot 'artifacts'
      try { Invoke-Go test ./internal/desktop -run 'Test(Preview|CapturePreview)' -count=1 }
      finally { $env:STOOLS_PREVIEW_DIR = $savedPreview }
    }
    'cross' {
      $parts = $Platform.Split('/')
      if ($parts.Count -ne 2) { throw 'Use a GOOS/GOARCH target, e.g. linux/amd64' }
      $env:GOOS, $env:GOARCH = $parts
      New-Item -ItemType Directory -Force -Path artifacts | Out-Null
      Invoke-Go build -o "artifacts/stools-$($parts -join '-').bin" .
    }
    'race' { $env:CGO_ENABLED = '1'; Invoke-Go test -race ./... }
    'recorder-smoke' {
      $savedRecorderSmoke = $env:STOOLS_RECORDER_SMOKE
      $savedRecorderHelper = $env:STOOLS_RECORDER_HELPER
      try {
        Build-Recorder 'windows/amd64'
        $env:STOOLS_RECORDER_HELPER = Join-Path $projectRoot 'resources/windows-amd64/bin/stools-recorder.exe'
        $env:STOOLS_RECORDER_SMOKE = '1'
        Invoke-Go test ./internal/screen/recording/winrec -run TestNativeRecording -count=1 -timeout=60s -v
      } finally { $env:STOOLS_RECORDER_SMOKE = $savedRecorderSmoke; $env:STOOLS_RECORDER_HELPER = $savedRecorderHelper }
    }
    'recorder-soak' {
      $savedRecorderSmoke, $savedRecorderHelper, $savedRecorderSeconds = $env:STOOLS_RECORDER_SMOKE, $env:STOOLS_RECORDER_HELPER, $env:STOOLS_RECORDER_SECONDS
      try {
        Build-Recorder 'windows/amd64'
        $env:STOOLS_RECORDER_HELPER = Join-Path $projectRoot 'resources/windows-amd64/bin/stools-recorder.exe'
        $env:STOOLS_RECORDER_SMOKE = '1'
        $env:STOOLS_RECORDER_SECONDS = [string]$RecordingSeconds
        Invoke-Go test ./internal/screen/recording/winrec -run TestNativeRecording -count=1 "-timeout=$($RecordingSeconds + 120)s" -v
      } finally { $env:STOOLS_RECORDER_SMOKE, $env:STOOLS_RECORDER_HELPER, $env:STOOLS_RECORDER_SECONDS = $savedRecorderSmoke, $savedRecorderHelper, $savedRecorderSeconds }
    }
    'native-smoke' {
      $savedScreenSmoke, $savedNativeE2E = $env:STOOLS_SCREEN_SMOKE, $env:STOOLS_NATIVE_E2E
      try {
        $env:STOOLS_SCREEN_SMOKE = '1'
        $env:STOOLS_NATIVE_E2E = '1'
        Invoke-Go test ./internal/screen -run TestNativeCaptureSmoke -count=1
        Invoke-Go test -tags e2e ./internal/app -run TestNativeCaptureWorkflow -count=1 -timeout=120s
      } finally {
        $env:STOOLS_SCREEN_SMOKE, $env:STOOLS_NATIVE_E2E = $savedScreenSmoke, $savedNativeE2E
      }
    }
  }
} finally {
  $env:PATH, $env:GOTOOLCHAIN, $env:CGO_ENABLED = $savedPath, $savedToolchain, $savedCgo
  $env:GOOS, $env:GOARCH = $savedGoos, $savedGoarch
  $env:GOROOT = $savedGoroot
  $env:TMP = $savedTmp
  Pop-Location
}
