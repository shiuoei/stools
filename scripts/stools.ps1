param(
  [ValidateSet('dev', 'check', 'test', 'build', 'clean', 'keygen', 'signing-check', 'verify-updates', 'doctor', 'fmt', 'preview', 'cross', 'race', 'native-smoke', 'updater-smoke', 'tray-smoke', 'recorder-smoke', 'recorder-soak', 'cutout-benchmark', 'cutout-prepare', 'cutout-dev', 'cutout-smoke')]
  [string]$Command = 'dev',
  [string]$Platform = 'windows/amd64',
  [string]$Output = '',
  [switch]$Installer,
  [switch]$Upload,
  [ValidateRange(30,600)]
  [int]$RecordingSeconds = 120
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
. (Join-Path $PSScriptRoot 'build-paths.ps1')

function Invoke-Go {
  & $script:GoBinary @args
  if ($LASTEXITCODE -ne 0) { throw "Go command failed with exit code $LASTEXITCODE" }
}

function Get-GoFiles {
  $packageDirs = Invoke-Go list -f '{{.Dir}}' ./...
  @($packageDirs | ForEach-Object { Get-ChildItem -LiteralPath $_ -Filter '*.go' -File | Select-Object -ExpandProperty FullName })
}

function Build-Recorder([string]$Target, [string]$Source = '') {
  if ($Target -ne 'windows/amd64') { return }
  $helperDir = Join-Path $script:StoolsReleaseRoot '_helpers/windows-amd64/bin'
  if ($Source) { $helperDir = Join-Path $Source 'resources/windows-amd64/bin' }
  $null = Resolve-StoolsBuildPath $helperDir
  New-Item -ItemType Directory -Force -Path $helperDir | Out-Null
  Invoke-Go build -trimpath -o (Join-Path $helperDir 'stools-recorder.exe') ./cmd/stools-recorder
}

$projectRoot = Split-Path -Parent $PSScriptRoot
if ($Command -eq 'clean') { Clear-StoolsBuildWork; return }
$version = (Get-Content -LiteralPath (Join-Path $projectRoot 'mygo.json') -Raw | ConvertFrom-Json).version
$layout = Get-StoolsBuildLayout -Version $version -Output $Output -ForBuild
$versionOutput = $layout.Root
$savedPath, $savedToolchain, $savedCgo = $env:PATH, $env:GOTOOLCHAIN, $env:CGO_ENABLED
$savedGoos, $savedGoarch = $env:GOOS, $env:GOARCH
$savedGoroot = $env:GOROOT
$savedCutoutDir = $env:STOOLS_CUTOUT_DIR
$buildEnvironment = Enter-StoolsBuildEnvironment
Push-Location -LiteralPath $projectRoot
try {
  $launcher = Get-Command go1.27.3 -ErrorAction SilentlyContinue
  if (-not $launcher) { $launcher = Get-Command go -ErrorAction Stop }
  $sdkRoot = (& $launcher.Source env GOROOT).Trim()
  if ($LASTEXITCODE -ne 0) { throw 'Unable to resolve the Go SDK' }
  $script:GoBinary = Join-Path $sdkRoot 'bin/go.exe'
  # MyGo starts its own `go` processes; pin those to the same SDK too.
  $env:PATH = "$(Join-Path $sdkRoot 'bin');$savedPath"
  $env:GOTOOLCHAIN = 'local'
  $env:GOROOT = $sdkRoot
  $env:CGO_ENABLED = '0'
  $env:GOOS = 'windows'
  $env:GOARCH = 'amd64'
  $actual = (& $script:GoBinary env GOVERSION).Trim()
  if ($actual -ne 'go1.27.3') { throw "Expected go1.27.3, found $actual" }
  switch ($Command) {
    'cutout-benchmark' { . (Join-Path $PSScriptRoot 'cutout-benchmark.ps1') -Mode benchmark }
    'cutout-prepare' { . (Join-Path $PSScriptRoot 'cutout-benchmark.ps1') -Mode prepare }
    { $_ -in @('dev', 'cutout-dev') } {
      if ($Command -eq 'cutout-dev') {
        . (Join-Path $PSScriptRoot 'cutout-benchmark.ps1') -Mode prepare
      }
      $env:STOOLS_CUTOUT_DIR = Resolve-StoolsBuildPath (Join-Path $script:StoolsReleaseRoot '_helpers/cutout-u2netp')
      $workspace = New-StoolsBuildSource
      try {
        Build-Recorder 'windows/amd64' $workspace.Path
        $devHelper = Resolve-StoolsBuildPath (Join-Path $script:StoolsReleaseRoot '_helpers/stools-dev.exe')
        Invoke-Go build -trimpath -o $devHelper ./cmd/stools-dev
        & $devHelper -root $projectRoot -stage $workspace.Path -go $script:GoBinary
        if ($LASTEXITCODE -ne 0) { throw 'Development session failed' }
      } finally { Remove-StoolsBuildSource $workspace }
    }
    'doctor' { Invoke-Go tool mygo doctor }
    'keygen' { Invoke-Go tool mygo keygen -o (Join-Path $env:APPDATA 'mygo/update-keys/stools') }
    'signing-check' { Invoke-Go run ./cmd/stools-release -mode check-key }
    'verify-updates' {
      $signedLayout = Get-StoolsBuildLayout -Version $version -Output $Output
      Test-StoolsBuildReceipt $signedLayout $version
      Invoke-Go run ./cmd/stools-release -mode verify -dir $signedLayout.Bundle -json
    }
    'fmt' { & (Join-Path $sdkRoot 'bin/gofmt.exe') -w @(Get-GoFiles); if ($LASTEXITCODE -ne 0) { throw 'gofmt failed' } }
    'test' { Invoke-Go test ./... }
    'check' {
      & (Join-Path $PSScriptRoot 'build-paths_test.ps1')
      $goFiles = @(Get-GoFiles)
      $unformatted = & (Join-Path $sdkRoot 'bin/gofmt.exe') -l @goFiles
      if ($LASTEXITCODE -ne 0 -or $unformatted) { throw "Run scripts/stools.ps1 fmt: $unformatted" }
      Invoke-Go vet ./...
      Invoke-Go tool mygo vet .
      Invoke-Go test ./...
      Invoke-Go build ./...
    }
    'build' {
      $workspace = $null
      try {
        if ($Platform -eq 'windows/amd64') { Write-StoolsBuildReceipt $layout $version 'building' }
        $workspace = New-StoolsBuildSource
        Build-Recorder $Platform $workspace.Path
        # Go flag parsing stops at the source argument, so keep it last.
        $buildArguments = @('tool', 'mygo', 'build', '-platform', $Platform, '-o', $versionOutput)
        if (-not $Installer) { $buildArguments += '-skip-installer' }
        if ($Upload) { $buildArguments += '-upload' }
        $buildArguments += $workspace.Path
        Invoke-Go @buildArguments
        if ($Platform -eq 'windows/amd64') { Write-StoolsBuildReceipt $layout $version 'complete' }
      } catch {
        if ($Platform -eq 'windows/amd64') { Write-StoolsBuildReceipt $layout $version 'failed' }
        throw
      } finally { if ($workspace) { Remove-StoolsBuildSource $workspace } }
    }
    'preview' {
      $savedPreview = $env:STOOLS_PREVIEW_DIR
      $env:STOOLS_PREVIEW_DIR = Join-Path $script:StoolsReleaseRoot 'previews'
      New-Item -ItemType Directory -Force -Path $env:STOOLS_PREVIEW_DIR | Out-Null
      try { Invoke-Go test ./internal/desktop -run 'Test(Preview|CapturePreview)' -count=1 }
      finally { $env:STOOLS_PREVIEW_DIR = $savedPreview }
    }
    'cross' {
      $parts = $Platform.Split('/')
      if ($parts.Count -ne 2) { throw 'Use a GOOS/GOARCH target, e.g. linux/amd64' }
      $env:GOOS, $env:GOARCH = $parts
      $crossOutput = Resolve-StoolsBuildPath (Join-Path $versionOutput "cross/stools-$($parts -join '-').bin")
      Invoke-Go build -o $crossOutput .
    }
    'race' { $env:CGO_ENABLED = '1'; Invoke-Go test -race ./... }
    'recorder-smoke' {
      $savedRecorderSmoke = $env:STOOLS_RECORDER_SMOKE
      $savedRecorderHelper = $env:STOOLS_RECORDER_HELPER
      try {
        Build-Recorder 'windows/amd64'
        $env:STOOLS_RECORDER_HELPER = Join-Path $script:StoolsReleaseRoot '_helpers/windows-amd64/bin/stools-recorder.exe'
        $env:STOOLS_RECORDER_SMOKE = '1'
        Invoke-Go test ./internal/screen/recording/winrec -run TestNativeRecording -count=1 -timeout=60s -v
      } finally { $env:STOOLS_RECORDER_SMOKE = $savedRecorderSmoke; $env:STOOLS_RECORDER_HELPER = $savedRecorderHelper }
    }
    'recorder-soak' {
      $savedRecorderSmoke, $savedRecorderHelper, $savedRecorderSeconds = $env:STOOLS_RECORDER_SMOKE, $env:STOOLS_RECORDER_HELPER, $env:STOOLS_RECORDER_SECONDS
      try {
        Build-Recorder 'windows/amd64'
        $env:STOOLS_RECORDER_HELPER = Join-Path $script:StoolsReleaseRoot '_helpers/windows-amd64/bin/stools-recorder.exe'
        $env:STOOLS_RECORDER_SMOKE = '1'
        $env:STOOLS_RECORDER_SECONDS = [string]$RecordingSeconds
        Invoke-Go test ./internal/screen/recording/winrec -run TestNativeRecording -count=1 "-timeout=$($RecordingSeconds + 120)s" -v
      } finally { $env:STOOLS_RECORDER_SMOKE, $env:STOOLS_RECORDER_HELPER, $env:STOOLS_RECORDER_SECONDS = $savedRecorderSmoke, $savedRecorderHelper, $savedRecorderSeconds }
    }
    { $_ -in @('native-smoke', 'updater-smoke', 'tray-smoke', 'cutout-smoke') } {
      $savedScreenSmoke, $savedNativeE2E = $env:STOOLS_SCREEN_SMOKE, $env:STOOLS_NATIVE_E2E
      $savedBuildSource = $env:STOOLS_BUILD_SOURCE
      $workspace = New-StoolsBuildSource
      try {
        $env:STOOLS_BUILD_SOURCE = $workspace.Path
        $env:STOOLS_SCREEN_SMOKE = '1'
        $env:STOOLS_NATIVE_E2E = '1'
        if ($Command -eq 'cutout-smoke') {
          Invoke-Go test -tags e2e ./internal/app -run TestNativeCutoutWorkflow -count=1 -timeout=120s -v
        } elseif ($Command -eq 'tray-smoke') {
          Invoke-Go test -tags e2e ./internal/app -run TestNativeTrayWorkflow -count=1 -timeout=120s -v
        } elseif ($Command -eq 'updater-smoke') {
          Invoke-Go test -tags e2e ./internal/app -run TestNativeUpdaterWorkflow -count=1 -timeout=120s -v
        } else {
          Invoke-Go test ./internal/screen -run TestNativeCaptureSmoke -count=1
          Invoke-Go test -tags e2e ./internal/app -run TestNativeCaptureWorkflow -count=1 -timeout=120s
        }
      } finally {
        $env:STOOLS_SCREEN_SMOKE, $env:STOOLS_NATIVE_E2E = $savedScreenSmoke, $savedNativeE2E
        $env:STOOLS_BUILD_SOURCE = $savedBuildSource
        Remove-StoolsBuildSource $workspace
      }
    }
  }
} finally {
  $env:STOOLS_CUTOUT_DIR = $savedCutoutDir
  $env:PATH, $env:GOTOOLCHAIN, $env:CGO_ENABLED = $savedPath, $savedToolchain, $savedCgo
  $env:GOOS, $env:GOARCH = $savedGoos, $savedGoarch
  $env:GOROOT = $savedGoroot
  Exit-StoolsBuildEnvironment $buildEnvironment
  Pop-Location
}
