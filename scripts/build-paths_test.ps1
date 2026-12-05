$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
. (Join-Path $PSScriptRoot 'build-paths.ps1')

function Expect-Failure([scriptblock]$Action, [string]$Pattern) {
  $failed = $false
  try { & $Action | Out-Null } catch {
    if ($_.Exception.Message -notlike $Pattern) { throw }
    $failed = $true
  }
  if (-not $failed) { throw "Expected failure: $Pattern" }
}

$originalProject = $script:StoolsProjectRoot
$originalReleases = $script:StoolsReleaseRoot
$fixture = Resolve-StoolsBuildPath (Join-Path $originalReleases ('_verify/build-paths-' + [guid]::NewGuid().ToString('N')))
New-Item -ItemType Directory -Path $fixture -Force | Out-Null
try {
  $script:StoolsProjectRoot = $fixture
  $script:StoolsReleaseRoot = Join-Path $fixture 'build/releases'
  foreach ($name in @('cmd', 'internal', 'resources')) { New-Item -ItemType Directory -Path (Join-Path $fixture $name) | Out-Null }
  foreach ($name in @('main.go', 'main_e2e.go', 'go.mod', 'go.sum', 'mygo.json', 'CHANGELOG.md', 'RELEASES.md')) {
    [IO.File]::WriteAllText((Join-Path $fixture $name), 'fixture', [Text.UTF8Encoding]::new($false))
  }
  Expect-Failure { Resolve-StoolsBuildPath (Join-Path $fixture 'artifacts') } '*must stay inside*'
  Expect-Failure { Resolve-StoolsBuildPath (Join-Path $fixture 'build/releases-other') } '*must stay inside*'
  Expect-Failure { Resolve-StoolsBuildPath (Join-Path $script:StoolsReleaseRoot '../../outside') } '*must stay inside*'

  $active = New-StoolsBuildSource
  if (-not (Test-Path -LiteralPath (Join-Path $active.Path 'main_e2e.go'))) { throw 'Native smoke-test entry missing from workspace' }
  Expect-Failure { $unexpected = Open-StoolsWorkspaceLock (Join-Path $active.Path '.stools-work.lock') ([IO.FileMode]::Open); $unexpected.Dispose() } '*'
  $abandoned = New-StoolsBuildSource
  $abandoned.Lock.Dispose()
  $unowned = Join-Path $script:StoolsReleaseRoot '_work/source-unowned'
  New-Item -ItemType Directory -Path $unowned | Out-Null
  [IO.File]::WriteAllText((Join-Path $unowned 'keep.txt'), 'do not delete')
  Clear-StoolsBuildWork
  if (-not (Test-Path -LiteralPath $active.Path)) { throw 'Active workspace removed' }
  if (Test-Path -LiteralPath $abandoned.Path) { throw 'Abandoned owned workspace retained' }
  if (-not (Test-Path -LiteralPath (Join-Path $unowned 'keep.txt'))) { throw 'Unowned workspace modified' }

  # A separate PowerShell process must also leave the parent's live workspace
  # intact. Use ArgumentList rather than interpolating file paths into code.
  $probeScript = Join-Path $fixture 'cleanup-probe.ps1'
  [IO.File]::WriteAllText($probeScript, @'
param($SharedScript, $ProjectRoot, $ReleaseRoot, $ActivePath)
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
. $SharedScript
$script:StoolsProjectRoot = $ProjectRoot
$script:StoolsReleaseRoot = $ReleaseRoot
Clear-StoolsBuildWork
if (-not (Test-Path -LiteralPath $ActivePath)) { throw 'Another process removed the active workspace' }
'@, [Text.UTF8Encoding]::new($false))
  $startInfo = [Diagnostics.ProcessStartInfo]::new()
  $startInfo.FileName = (Get-Process -Id $PID).Path
  $startInfo.UseShellExecute = $false
  $startInfo.CreateNoWindow = $true
  foreach ($argument in @('-NoLogo', '-NoProfile', '-NonInteractive', '-File', $probeScript,
    (Join-Path $PSScriptRoot 'build-paths.ps1'), $script:StoolsProjectRoot, $script:StoolsReleaseRoot, $active.Path)) {
    $startInfo.ArgumentList.Add($argument)
  }
  $probe = [Diagnostics.Process]::Start($startInfo)
  try {
    if (-not $probe.WaitForExit(15000)) { throw 'Workspace cleanup probe timed out' }
    if ($probe.ExitCode -ne 0) { throw 'Cross-process workspace lock test failed' }
  } finally {
    if (-not $probe.HasExited) { $probe.Kill(); $probe.WaitForExit() }
    $probe.Dispose()
  }
  $activePath = $active.Path
  Remove-StoolsBuildSource $active
  if (Test-Path -LiteralPath $activePath) { throw 'Workspace not cleaned on completion' }

  $custom = Join-Path $script:StoolsReleaseRoot 'custom/0.7.0'
  $layout = Get-StoolsBuildLayout -Version '0.7.0' -Output $custom -ForBuild
  New-Item -ItemType Directory -Path $layout.Bundle -Force | Out-Null
  $exe = Join-Path $layout.Bundle 'STools.exe'
  [IO.File]::WriteAllText($exe, 'fresh binary')
  Write-StoolsBuildReceipt $layout '0.7.0' 'building'
  Expect-Failure { Get-StoolsBuildLayout -Version '0.7.0' } '*incomplete or failed*'
  Write-StoolsBuildReceipt $layout '0.7.0' 'complete'
  $selected = Get-StoolsBuildLayout -Version '0.7.0'
  if ($selected.Root -ne $custom -or $selected.Assets -ne (Join-Path $custom 'assets')) { throw 'Default packaging ignored custom output' }
  Test-StoolsBuildReceipt $selected '0.7.0'
  [IO.File]::WriteAllText($exe, 'changed binary')
  Expect-Failure { Test-StoolsBuildReceipt $selected '0.7.0' } '*changed after compilation*'
  [IO.File]::WriteAllText($exe, 'fresh binary')
  [IO.File]::WriteAllText((Join-Path $layout.Bundle 'unexpected.txt'), 'unexpected')
  Expect-Failure { Test-StoolsBuildReceipt $selected '0.7.0' } '*unexpected files*'
  Write-StoolsBuildReceipt $layout '0.7.0' 'failed'
  Expect-Failure { Get-StoolsBuildLayout -Version '0.7.0' } '*incomplete or failed*'
  Write-Output 'Build path, same-process/cross-process workspace locks, cleanup, custom output, failed build and artifact integrity tests passed.'
} finally {
  $script:StoolsProjectRoot = $originalProject
  $script:StoolsReleaseRoot = $originalReleases
  # The fixture was created by this test and must remain within the build root.
  $fixture = Resolve-StoolsBuildPath $fixture
  Remove-Item -LiteralPath $fixture -Recurse -Force
}
