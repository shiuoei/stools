param(
  [ValidateSet('validate', 'package')]
  [string]$Command = 'validate',
  [Parameter(Mandatory = $true)]
  [string]$Tag,
  [string]$Output = ''
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
. (Join-Path $PSScriptRoot 'build-paths.ps1')

$projectRoot = Split-Path -Parent $PSScriptRoot
$config = Get-Content -LiteralPath (Join-Path $projectRoot 'mygo.json') -Raw -Encoding UTF8 | ConvertFrom-Json
$version = [string]$config.version
if ($Tag -cnotmatch '^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$') {
  throw 'Release tags must be stable versions such as v0.8.0.'
}
if ($Tag -cne "v$version") {
  throw "Tag $Tag does not match mygo.json version $version."
}

function Get-VersionNotes([string]$Name) {
  $text = Get-Content -LiteralPath (Join-Path $projectRoot $Name) -Raw -Encoding UTF8
  $pattern = '(?ms)^##[\t ]+' + [regex]::Escape($version) + '[\t ]*\r?\n(?<notes>.*?)(?=^##[\t ]+|\z)'
  $sections = [regex]::Matches($text, $pattern)
  if ($sections.Count -ne 1 -or [string]::IsNullOrWhiteSpace($sections[0].Groups['notes'].Value)) {
    throw "$Name must contain exactly one nonempty '## $version' section."
  }
  return $sections[0].Groups['notes'].Value.Trim()
}

$notes = Get-VersionNotes 'RELEASES.md'
$null = Get-VersionNotes 'CHANGELOG.md'
if ($Command -eq 'validate') {
  Write-Output "Validated $Tag and versioned release notes."
  return
}

$layout = Get-StoolsBuildLayout -Version $version -Output $Output
Test-StoolsBuildReceipt $layout $version
$bundle = $layout.Bundle
$exe = Join-Path $bundle 'STools.exe'
$helper = Join-Path $bundle 'bin/stools-recorder.exe'
$installerName = "$($config.slug)-setup-$version-amd64.exe"
$installer = Join-Path $bundle $installerName
foreach ($required in @($exe, $helper, $installer, (Join-Path $bundle 'licenses/mygo.txt'))) {
  if (-not (Test-Path -LiteralPath $required -PathType Leaf)) {
    throw "Missing packaged resource: $required. Run scripts/stools.ps1 build -Installer first."
  }
}
if ((Get-Item -LiteralPath $exe).VersionInfo.ProductVersion -cne $version) {
  throw 'Packaged executable version differs from mygo.json. Rebuild with MyGo.'
}
$signedJSON = & (Join-Path $PSScriptRoot 'stools.ps1') verify-updates -Output $layout.Root
$signedNames = @(($signedJSON -join [Environment]::NewLine) | ConvertFrom-Json)

$outputDir = $layout.Assets
$archiveName = "STools-$version-windows-amd64.zip"
$archive = Join-Path $outputDir $archiveName
$checksum = "$archive.sha256"
$setupOutput = Join-Path $outputDir $installerName
$setupChecksum = "$setupOutput.sha256"
$notesFile = Join-Path $outputDir 'release-notes.md'
$sumsFile = Join-Path $outputDir 'SHA256SUMS'
$signedOutputs = @($signedNames | ForEach-Object { Join-Path $outputDir $_ })
foreach ($target in (@($archive, $checksum, $setupOutput, $setupChecksum, $notesFile, $sumsFile) + $signedOutputs)) {
  if (Test-Path -LiteralPath $target) { throw "Release output already exists: $target. Use a fresh output directory." }
}
New-Item -ItemType Directory -Force -Path $outputDir | Out-Null
# Only package the runtime entries recorded by MyGo. Signed archives, deltas,
# manifests and the installer are separate release assets.
$portableRoots = @(Get-Content -LiteralPath (Join-Path $bundle '.mygo-files') -Encoding UTF8 | Where-Object { $_ -ne '' })
Add-Type -AssemblyName System.IO.Compression.FileSystem
$zip = [IO.Compression.ZipFile]::Open($archive, [IO.Compression.ZipArchiveMode]::Create)
try {
  foreach ($file in Get-ChildItem -LiteralPath $bundle -File -Recurse -Force) {
    $relative = $file.FullName.Substring($bundle.Length + 1).Replace('\', '/')
    $installed = $relative -eq '.mygo-files'
    foreach ($root in $portableRoots) { if ($relative -eq $root -or $relative.StartsWith($root + '/', [StringComparison]::Ordinal)) { $installed = $true; break } }
    if (-not $installed) { continue }
    [IO.Compression.ZipFileExtensions]::CreateEntryFromFile($zip, $file.FullName, $relative, [IO.Compression.CompressionLevel]::Optimal) | Out-Null
  }
} finally { $zip.Dispose() }
Copy-Item -LiteralPath $installer -Destination $setupOutput
foreach ($name in $signedNames) { Copy-Item -LiteralPath (Join-Path $bundle $name) -Destination (Join-Path $outputDir $name) }
$utf8 = [Text.UTF8Encoding]::new($false)
foreach ($asset in @($archive, $setupOutput)) {
  $hash = (Get-FileHash -LiteralPath $asset -Algorithm SHA256).Hash.ToLowerInvariant()
  $assetName = [IO.Path]::GetFileName($asset)
  [IO.File]::WriteAllText("$asset.sha256", "$hash  $assetName`n", $utf8)
}
[IO.File]::WriteAllText($notesFile, "$notes`n", $utf8)
$sumLines = foreach ($asset in Get-ChildItem -LiteralPath $outputDir -File | Sort-Object Name) {
  if ($asset.Name -in @('SHA256SUMS', 'release-notes.md', 'update-windows-amd64.json') -or $asset.Extension -eq '.sha256') { continue }
  $hash = (Get-FileHash -LiteralPath $asset.FullName -Algorithm SHA256).Hash.ToLowerInvariant()
  "$hash  $($asset.Name)"
}
[IO.File]::WriteAllText($sumsFile, (($sumLines -join "`n") + "`n"), $utf8)
Write-Output "Prepared portable ZIP, installer, verified signed updates, install.ps1, checksums and release notes."
