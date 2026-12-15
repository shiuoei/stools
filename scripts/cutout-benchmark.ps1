# Called from stools.ps1 with the pinned build environment. No app release changes.
param([ValidateSet('prepare','benchmark')][string]$Mode)
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
$cache = Resolve-StoolsBuildPath (Join-Path $script:StoolsReleaseRoot '_cache/cutout')
$null = New-Item -ItemType Directory -Force -Path $cache

function Get-CutoutFixture([string]$Name, [string]$Url, [string]$Hash) {
  $path = Resolve-StoolsBuildPath (Join-Path $cache $Name)
  if (!(Test-Path -LiteralPath $path)) {
    $partial = Resolve-StoolsBuildPath (Join-Path $cache ([IO.Path]::GetRandomFileName()))
    try {
      & curl.exe -fsSL --proto '=https' --retry 2 --max-time 600 -o $partial $Url
      if ($LASTEXITCODE -ne 0 -or (Get-FileHash -LiteralPath $partial).Hash -ne $Hash) { throw "Invalid download: $Name" }
      [IO.File]::Move($partial, $path)
    } finally {
      if (Test-Path -LiteralPath $partial) { Remove-Item -LiteralPath $partial }
    }
  }
  if ((Get-FileHash -LiteralPath $path).Hash -ne $Hash) { throw "Invalid fixture hash: $Name" }
}

$ort = 'onnxruntime-win-x64-1.23.2'
Get-CutoutFixture "$ort.zip" "https://github.com/microsoft/onnxruntime/releases/download/v1.23.2/$ort.zip" '0B38DF9AF21834E41E73D602D90DB5CB06DBD1CA618948B8F1D66D607AC9F3CD'
$null = Resolve-StoolsBuildPath (Join-Path $cache $ort)
& tar.exe -xf "$cache/$ort.zip" -C $cache "$ort/include" "$ort/lib/onnxruntime.dll" "$ort/LICENSE" "$ort/ThirdPartyNotices.txt"
if ($LASTEXITCODE -ne 0) { throw 'Cannot extract ONNX Runtime' }

$models = [ordered]@{
  'u2netp' = '309C8469258DDA742793DCE0EBEA8E6DD393174F89934733ECC8B14C76F4DDD8'
}
if ($Mode -eq 'benchmark') {
  $models['u2net'] = '8D10D2F3BB75AE3B6D527C77944FC5E7DCD94B29809D47A739A7A728A912B491'
  $models['isnet-general-use'] = '60920E99C45464F2BA57BEE2AD08C919A52BBF852739E96947FBB4358C0D964A'
}

if ($Mode -eq 'benchmark') {
  # Locate the installed x64 compiler, without changing PATH or writing to the source tree.
  $vswhere = Join-Path $env:ProgramFiles -ChildPath 'Microsoft Visual Studio/Installer/vswhere.exe'
  if (!(Test-Path $vswhere)) { $vswhere = Join-Path ([Environment]::GetFolderPath('ProgramFilesX86')) 'Microsoft Visual Studio/Installer/vswhere.exe' }
  $vs = & $vswhere -latest -products '*' -requires Microsoft.VisualStudio.Component.VC.Tools.x86.x64 -property installationPath
  if (!$vs) { throw 'MSVC x64 Build Tools are required to build the benchmark worker.' }
  $vcVersion = (Get-Content -LiteralPath "$vs/VC/Auxiliary/Build/Microsoft.VCToolsVersion.default.txt" -Raw).Trim()
  $vc = "$vs/VC/Tools/MSVC/$vcVersion"
  $kits = (Get-ItemProperty -LiteralPath 'HKLM:\SOFTWARE\Microsoft\Windows Kits\Installed Roots' -Name KitsRoot10).KitsRoot10
  $kit = Get-ChildItem -Directory "$kits/Include" | Where-Object { Test-Path "$($_.FullName)/um/windows.h" } | Sort-Object Name -Descending | Select-Object -First 1
  $inc = $kit.FullName
  $lib = "$kits/Lib/$($kit.Name)"
}
foreach ($model in $models.Keys) {
  Get-CutoutFixture "$model.onnx" "https://github.com/danielgatis/rembg/releases/download/v0.0.0/$model.onnx" $models[$model]
  $dir = Resolve-StoolsBuildPath (Join-Path $script:StoolsReleaseRoot "_helpers/cutout-$model")
  $null = New-Item -ItemType Directory -Force -Path $dir
  if ($Mode -eq 'benchmark') {
    $def = if ($model -eq 'isnet-general-use') { '/DCUTOUT_ISNET' } else { '/DCUTOUT_U2NET' }
    & "$vc/bin/Hostx64/x64/cl.exe" /nologo $def /std:c++17 /utf-8 /MT /O2 /EHsc /Brepro "/I$vc/include" "/I$inc/shared" "/I$inc/um" "/I$inc/ucrt" "/I$cache/$ort/include" "/Fo$dir/worker.obj" "/Fe$dir/cutout-worker.exe" native/cutout-worker/main.cpp /link "/LIBPATH:$vc/lib/x64" "/LIBPATH:$lib/um/x64" "/LIBPATH:$lib/ucrt/x64" /Brepro
    if ($LASTEXITCODE -ne 0) { throw 'Worker compilation failed' }
  }
  Copy-Item -LiteralPath "$cache/$ort/lib/onnxruntime.dll" -Destination $dir
  Copy-Item -LiteralPath "$cache/$model.onnx" -Destination "$dir/model.onnx"
}
if ($Mode -eq 'prepare') {
  $env:STOOLS_CUTOUT_DIR = $dir
  Invoke-Go test ./internal/app -run '^TestCutoutNative$' -count=1 -timeout=90s
  Get-CutoutFixture 'U2Net-LICENSE.txt' 'https://raw.githubusercontent.com/xuebinqin/U-2-Net/master/LICENSE' 'C71D239DF91726FC519C6EB72D318EC65820627232B2F796219E87DCF35D0AB4'
  Get-CutoutFixture 'rembg-LICENSE.txt' 'https://raw.githubusercontent.com/danielgatis/rembg/main/LICENSE.txt' '90A3215072968FD304669C5389F04F1274A587ABDD0507D99DEAD0F5511F8999'
  $bundle = Resolve-StoolsBuildPath (Join-Path $script:StoolsReleaseRoot '_helpers/cutout-u2netp.zip')
  Add-Type -AssemblyName System.IO.Compression
  $partial = Resolve-StoolsBuildPath ($bundle + '.' + [guid]::NewGuid().ToString('N') + '.tmp')
  $stream = [IO.File]::Open($partial, [IO.FileMode]::CreateNew)
  try {
    $archive = [IO.Compression.ZipArchive]::new($stream, [IO.Compression.ZipArchiveMode]::Create)
    try {
      foreach ($file in @("$dir/onnxruntime.dll", "$dir/model.onnx", "$cache/$ort/LICENSE", "$cache/$ort/ThirdPartyNotices.txt", "$cache/U2Net-LICENSE.txt", "$cache/rembg-LICENSE.txt")) {
        $entry = $archive.CreateEntry([IO.Path]::GetFileName($file))
        $entry.LastWriteTime = [DateTimeOffset]::Parse('2026-01-01T00:00:00Z')
        $dest = $entry.Open()
        try {
          $source = [IO.File]::OpenRead($file)
          try { $source.CopyTo($dest) } finally { $source.Dispose() }
        } finally { $dest.Dispose() }
      }
    } finally { $archive.Dispose() }
  } finally { $stream.Dispose() }
  if (Test-Path -LiteralPath $bundle) {
    [IO.File]::Replace($partial, $bundle, [NullString]::Value)
  } else {
    [IO.File]::Move($partial, $bundle)
  }
  Write-Host "Offline cutout component: $((Get-Item $bundle).Length) bytes"
  return
}

Get-CutoutFixture 'products.parquet' 'https://huggingface.co/datasets/finegrain/finegrain-product-masks-lite/resolve/17c618f809f87091e35533e0c4dacda065448d7d/data/test-00000-of-00001.parquet' '09523852FE7B22F2F4C356EE209CD5384E18ECEFDF512658E95AE1B0C7C42AD3'
Get-CutoutFixture 'portrait.parquet' 'https://huggingface.co/datasets/nobg/P3M-10K/resolve/aaf6d9e153512212d180890b722a704b250aeb93/data/P3M_500_P-00000-of-00001.parquet' '3D07F22EC6C4763F7900FBC46F485F32CB3F5C43BE326E54BD913B55B6F83C64'
$previous = $env:STOOLS_CUTOUT_BENCH
try {
  $env:STOOLS_CUTOUT_BENCH = $script:StoolsReleaseRoot
  $reader = Resolve-StoolsBuildPath "$cache/parquet-reader"
  if (!(Test-Path "$reader/duckdb-1.4.4.dist-info")) {
    & uv pip install --cache-dir "$script:StoolsReleaseRoot/_cache/uv" --python (Get-Command python.exe).Source --target $reader --no-deps --only-binary :all: duckdb==1.4.4
    if ($LASTEXITCODE -ne 0) { throw 'Cannot prepare Parquet reader' }
  }
  & python.exe -B -I scripts/cutout-fixtures.py
  if ($LASTEXITCODE -ne 0) { throw 'Cannot prepare public test fixtures' }
  foreach ($suite in @('12MP','Products','Portrait','Comparison')) {
    Invoke-Go test -v ./internal/cutoutproc -run "^TestCutout$suite$" -count=1 -timeout=30m
  }
} finally { $env:STOOLS_CUTOUT_BENCH = $previous }
