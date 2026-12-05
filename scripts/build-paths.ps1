# Shared by local commands and CI. All generated project files live here.
$script:StoolsProjectRoot = Split-Path -Parent $PSScriptRoot
$script:StoolsReleaseRoot = [IO.Path]::GetFullPath((Join-Path $script:StoolsProjectRoot 'build/releases'))

function Resolve-StoolsBuildPath([string]$Path) {
  if (-not [IO.Path]::IsPathRooted($Path)) { $Path = Join-Path $script:StoolsProjectRoot $Path }
  $full = [IO.Path]::GetFullPath($Path).TrimEnd([IO.Path]::DirectorySeparatorChar, [IO.Path]::AltDirectorySeparatorChar)
  $root = $script:StoolsReleaseRoot
  $comparison = [StringComparison]::Ordinal
  if ([IO.Path]::DirectorySeparatorChar -eq '\') { $comparison = [StringComparison]::OrdinalIgnoreCase }
  if (-not $full.Equals($root, $comparison) -and -not $full.StartsWith($root + [IO.Path]::DirectorySeparatorChar, $comparison)) {
    throw "Build paths must stay inside $root : $full"
  }
  # A junction/symlink must not redirect a lexical child outside the build root.
  $ancestor = $full
  while ($ancestor -and -not $ancestor.Equals($script:StoolsProjectRoot, $comparison)) {
    if (Test-Path -LiteralPath $ancestor) {
      if ((Get-Item -LiteralPath $ancestor -Force).Attributes -band [IO.FileAttributes]::ReparsePoint) {
        throw "Build paths cannot traverse a link: $ancestor"
      }
    }
    $ancestor = [IO.Path]::GetDirectoryName($ancestor)
  }
  return $full
}

function Enter-StoolsBuildEnvironment {
  $root = Resolve-StoolsBuildPath $script:StoolsReleaseRoot
  $values = @{
    TMP = Join-Path $root '_tmp'
    TEMP = Join-Path $root '_tmp'
    TMPDIR = Join-Path $root '_tmp'
    GOTMPDIR = Join-Path $root '_tmp'
    GOCACHE = Join-Path $root '_cache/go-build'
    GOMODCACHE = Join-Path $root '_cache/mod'
    GOPATH = Join-Path $root '_cache/go'
    LOCALAPPDATA = Join-Path $root '_cache/user'
    XDG_CACHE_HOME = Join-Path $root '_cache/user'
    GOENV = 'off'
    GOTELEMETRY = 'off'
    GOTOOLCHAIN = 'local'
  }
  $saved = @{}
  foreach ($name in $values.Keys) {
    $saved[$name] = [Environment]::GetEnvironmentVariable($name, 'Process')
    if ($name -notin @('GOENV', 'GOTELEMETRY', 'GOTOOLCHAIN')) {
      $null = Resolve-StoolsBuildPath $values[$name]
    }
  }
  foreach ($name in $values.Keys) {
    if ($name -notin @('GOENV', 'GOTELEMETRY', 'GOTOOLCHAIN')) {
      New-Item -ItemType Directory -Force -Path $values[$name] | Out-Null
    }
  }
  # Stop root-module ./... checks before they enter caches or source snapshots.
  $marker = Join-Path $root 'go.mod'
  if (-not (Test-Path -LiteralPath $marker)) {
    [IO.File]::WriteAllText($marker, "module stools.local/releases`n`ngo 1.27.3`n", [Text.UTF8Encoding]::new($false))
  }
  foreach ($name in $values.Keys) { [Environment]::SetEnvironmentVariable($name, $values[$name], 'Process') }
  return $saved
}

function Exit-StoolsBuildEnvironment([hashtable]$Saved) {
  foreach ($name in $Saved.Keys) {
    if ($null -eq $Saved[$name]) {
      Remove-Item -LiteralPath "Env:$name" -ErrorAction SilentlyContinue
    } else {
      [Environment]::SetEnvironmentVariable($name, $Saved[$name], 'Process')
    }
  }
}

function Open-StoolsWorkspaceLock([string]$Path, [IO.FileMode]$Mode) {
  # .NET maps every FileShare value except None to a shared flock on Unix.
  # Windows needs Delete sharing so cleanup can remove a workspace while
  # holding its lock. Unix permits unlinking a file held with FileShare.None.
  $share = [IO.FileShare]::None
  if ([IO.Path]::DirectorySeparatorChar -eq '\') { $share = [IO.FileShare]::Delete }
  return [IO.File]::Open($Path, $Mode, [IO.FileAccess]::ReadWrite, $share)
}

function New-StoolsBuildSource {
  $token = [guid]::NewGuid().ToString('N')
  $source = Resolve-StoolsBuildPath (Join-Path $script:StoolsReleaseRoot ('_work/source-' + $token))
  New-Item -ItemType Directory -Path $source -Force | Out-Null
  $owner = @{ schema = 1; token = $token; project = $script:StoolsProjectRoot }
  $lock = Open-StoolsWorkspaceLock (Join-Path $source '.stools-work.lock') ([IO.FileMode]::CreateNew)
  $workspace = [pscustomobject]@{ Path = $source; Token = $token; Lock = $lock }
  try {
    # Publish ownership only after taking the lock so concurrent cleanup cannot
    # claim a freshly created Unix file before flock has been acquired.
    [IO.File]::WriteAllText((Join-Path $source '.stools-work.json'), ($owner | ConvertTo-Json), [Text.UTF8Encoding]::new($false))
    foreach ($name in @('main.go', 'main_e2e.go', 'go.mod', 'go.sum', 'mygo.json', 'CHANGELOG.md', 'RELEASES.md', 'cmd', 'internal', 'resources')) {
      Copy-Item -LiteralPath (Join-Path $script:StoolsProjectRoot $name) -Destination $source -Recurse
    }
    return $workspace
  } catch {
    Remove-StoolsBuildSource $workspace
    throw
  }
}

function Remove-StoolsBuildSource($Workspace) {
  try {
    if (-not $Workspace.Lock.CanRead) { throw 'Workspace lock is no longer held; cleanup refused.' }
    $source = Resolve-StoolsBuildPath $Workspace.Path
    $workRoot = Resolve-StoolsBuildPath (Join-Path $script:StoolsReleaseRoot '_work')
    if ([IO.Path]::GetDirectoryName($source) -ne $workRoot -or [IO.Path]::GetFileName($source) -cne ('source-' + $Workspace.Token)) {
      throw 'Refusing to clean a directory outside the owned workspace.'
    }
    $marker = Get-Content -LiteralPath (Join-Path $source '.stools-work.json') -Raw -Encoding UTF8 | ConvertFrom-Json
    if ($marker.schema -ne 1 -or $marker.token -cne $Workspace.Token -or $marker.project -ne $script:StoolsProjectRoot) {
      throw 'Workspace ownership changed; cleanup refused.'
    }
    # Reparse points cannot redirect recursive cleanup into another directory.
    if (Get-ChildItem -LiteralPath $source -Recurse -Force | Where-Object { $_.Attributes -band [IO.FileAttributes]::ReparsePoint } | Select-Object -First 1) {
      throw 'Workspace contains a link; cleanup refused.'
    }
    Remove-Item -LiteralPath $source -Recurse -Force
  } finally { $Workspace.Lock.Dispose() }
}

function Clear-StoolsBuildWork {
  $workRoot = Resolve-StoolsBuildPath (Join-Path $script:StoolsReleaseRoot '_work')
  if (-not (Test-Path -LiteralPath $workRoot)) { return }
  foreach ($dir in Get-ChildItem -LiteralPath $workRoot -Directory -Filter 'source-*') {
    $null = Resolve-StoolsBuildPath $dir.FullName
    $markerPath = Join-Path $dir.FullName '.stools-work.json'
    $lockPath = Join-Path $dir.FullName '.stools-work.lock'
    if (-not (Test-Path -LiteralPath $markerPath) -or -not (Test-Path -LiteralPath $lockPath)) { continue }
    try { $marker = Get-Content -LiteralPath $markerPath -Raw -Encoding UTF8 | ConvertFrom-Json } catch { continue }
    if (@('schema','project','token' | Where-Object { $_ -notin $marker.PSObject.Properties.Name }).Count) { continue }
    if ($marker.schema -ne 1 -or $marker.project -ne $script:StoolsProjectRoot -or $dir.Name -cne ('source-' + $marker.token)) { continue }
    try { $lock = Open-StoolsWorkspaceLock $lockPath ([IO.FileMode]::Open) }
    catch [IO.IOException] { continue } # Another command still owns this workspace.
    Remove-StoolsBuildSource ([pscustomobject]@{ Path = $dir.FullName; Token = $marker.token; Lock = $lock })
    Write-Output "Removed inactive workspace $($dir.Name)"
  }
}

function Write-StoolsBuildJson([string]$Path, $Value) {
  $path = Resolve-StoolsBuildPath $Path
  New-Item -ItemType Directory -Path ([IO.Path]::GetDirectoryName($path)) -Force | Out-Null
  $temporary = "$path.$([guid]::NewGuid().ToString('N')).tmp"
  try {
    [IO.File]::WriteAllText($temporary, ($Value | ConvertTo-Json -Depth 8), [Text.UTF8Encoding]::new($false))
    [IO.File]::Move($temporary, $path, $true)
  } finally { if (Test-Path -LiteralPath $temporary) { Remove-Item -LiteralPath $temporary } }
}

function Get-StoolsBuildLayout([string]$Version, [string]$Output = '', [switch]$ForBuild) {
  $latest = Resolve-StoolsBuildPath (Join-Path $script:StoolsReleaseRoot "_work/builds/$Version-windows-amd64.json")
  if ($Output) { $root = Resolve-StoolsBuildPath $Output }
  elseif (-not $ForBuild) {
    if (-not (Test-Path -LiteralPath $latest)) { throw 'No recorded build. Run scripts/stools.ps1 build -Installer first.' }
    $record = Get-Content -LiteralPath $latest -Raw -Encoding UTF8 | ConvertFrom-Json
    if ($record.version -cne $Version -or $record.status -cne 'complete') { throw 'The latest build is incomplete or failed. Rebuild before packaging.' }
    $root = Resolve-StoolsBuildPath $record.output
  } else { $root = Resolve-StoolsBuildPath (Join-Path $script:StoolsReleaseRoot $Version) }
  return [pscustomobject]@{
    Root = $root
    Bundle = Resolve-StoolsBuildPath (Join-Path $root 'windows-amd64')
    Assets = Resolve-StoolsBuildPath (Join-Path $root 'assets')
    Receipt = Resolve-StoolsBuildPath (Join-Path $root 'build-windows-amd64.json')
    Latest = $latest
  }
}

function Write-StoolsBuildReceipt($Layout, [string]$Version, [string]$Status) {
  $files = @()
  if ($Status -eq 'complete') {
    foreach ($file in Get-ChildItem -LiteralPath $Layout.Bundle -Recurse -File -Force) {
      $relative = $file.FullName.Substring($Layout.Bundle.Length + 1).Replace('\', '/')
      $files += @{ path = $relative; sha256 = (Get-FileHash -LiteralPath $file.FullName -Algorithm SHA256).Hash.ToLowerInvariant() }
    }
  }
  $receipt = @{ schema = 1; version = $Version; output = $Layout.Root; status = $Status; files = @($files) }
  Write-StoolsBuildJson $Layout.Receipt $receipt
  Write-StoolsBuildJson $Layout.Latest $receipt
}

function Test-StoolsBuildReceipt($Layout, [string]$Version) {
  if (-not (Test-Path -LiteralPath $Layout.Receipt)) { throw 'Missing build receipt. Rebuild with scripts/stools.ps1 build -Installer.' }
  $receipt = Get-Content -LiteralPath $Layout.Receipt -Raw -Encoding UTF8 | ConvertFrom-Json
  if ($receipt.schema -ne 1 -or $receipt.version -cne $Version -or $receipt.status -cne 'complete' -or $receipt.output -ne $Layout.Root -or $receipt.files.Count -eq 0) {
    throw 'Build receipt does not match this output. Rebuild before packaging.'
  }
  foreach ($entry in $receipt.files) {
    $file = Resolve-StoolsBuildPath (Join-Path $Layout.Bundle $entry.path)
    if (-not $file.StartsWith($Layout.Bundle + [IO.Path]::DirectorySeparatorChar, [StringComparison]::OrdinalIgnoreCase)) { throw 'Invalid build receipt path.' }
    if (-not (Test-Path -LiteralPath $file -PathType Leaf) -or (Get-FileHash -LiteralPath $file -Algorithm SHA256).Hash.ToLowerInvariant() -cne $entry.sha256) {
      throw 'Build output changed after compilation. Rebuild before packaging.'
    }
  }
  $actual = @(Get-ChildItem -LiteralPath $Layout.Bundle -Recurse -File -Force)
  if ($actual.Count -ne $receipt.files.Count) { throw 'Build output contains unexpected files. Rebuild before packaging.' }
}
