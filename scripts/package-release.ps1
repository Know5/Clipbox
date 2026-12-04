param([switch]$SkipBuild)
$ErrorActionPreference = 'Stop'
$repoRoot = Split-Path -Parent $PSScriptRoot
Push-Location $repoRoot
try {
    & (Join-Path $PSScriptRoot 'check-public-content.ps1')
    if (-not $SkipBuild) {
        & (Join-Path $PSScriptRoot 'check-headless.ps1')
        & (Join-Path $PSScriptRoot 'build-native.ps1')
    }
    $metadata = [IO.File]::ReadAllText((Join-Path $repoRoot 'metadata.go'))
    $version = [regex]::Match($metadata, 'appVersion\s*=\s*"([^"]+)"').Groups[1].Value
    if ($version -notmatch '^\d+\.\d+\.\d+$') { throw 'App version missing or invalid' }
    $native = Join-Path $repoRoot 'dist/native'
    $distRoot = [IO.Path]::GetFullPath((Join-Path $repoRoot 'dist'))
    $stage = Join-Path $distRoot ('package-' + [guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $stage | Out-Null
    $executables = @('ClipBox.exe', 'ClipBox-ocr.exe')
    foreach ($name in $executables) {
        $source = Join-Path $native $name
        if (-not (Test-Path -LiteralPath $source -PathType Leaf)) { throw "Missing $name" }
        Copy-Item -LiteralPath $source -Destination (Join-Path $stage $name)
    }
    if ((Get-Item -LiteralPath (Join-Path $native 'ClipBox.exe')).VersionInfo.FileVersion -ne $version) {
        throw 'Built executable version does not match metadata.go'
    }
    $documents = @(
        'README.md', 'CHANGELOG.md', 'ARCHITECTURE.md', 'CONTRIBUTING.md', 'SECURITY.md', 'LICENSE',
        'docs/PRIVACY.md', 'docs/PERFORMANCE.md', 'docs/architecture/0001-native-desktop.md',
        'performance/README.md', "performance/windows-$version.json"
    )
    foreach ($relativePath in $documents) {
        $destination = Join-Path $stage $relativePath
        [IO.Directory]::CreateDirectory((Split-Path -Parent $destination)) | Out-Null
        Copy-Item -LiteralPath (Join-Path $repoRoot $relativePath) -Destination $destination
    }
    $files = @($executables | ForEach-Object {
        $path = Join-Path $stage $_
        [ordered]@{name=$_;bytes=(Get-Item -LiteralPath $path).Length;sha256=(Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash.ToLowerInvariant()}
    })
    $manifest = [ordered]@{app='ClipBox';version=$version;architecture='native-go-mygo-sqlite';files=$files}
    [IO.File]::WriteAllText((Join-Path $stage 'release-manifest.json'), ($manifest | ConvertTo-Json -Depth 5) + "`n", [Text.UTF8Encoding]::new($false))
    $expected = @($executables + $documents + @('release-manifest.json') | Sort-Object)
    $actual = @(Get-ChildItem -LiteralPath $stage -File -Recurse | ForEach-Object { [IO.Path]::GetRelativePath($stage, $_.FullName).Replace('\','/') } | Sort-Object)
    if (Compare-Object $expected $actual) { throw 'Unexpected file in package staging directory' }
    $zipName = "ClipBox-$version-windows-amd64.zip"
    $zip = Join-Path $distRoot $zipName
    Compress-Archive -Path (Join-Path $stage '*') -DestinationPath $zip -Force
    $hash = (Get-FileHash -LiteralPath $zip -Algorithm SHA256).Hash.ToLowerInvariant()
    [IO.File]::WriteAllText(($zip + '.sha256'), ($hash + '  ' + $zipName + "`n"), [Text.UTF8Encoding]::new($false))
    $update = [ordered]@{
        app='ClipBox'; version=$version; platform='windows'; arch='amd64'; package=$zipName
        downloadUrl="https://github.com/Know5/Clipbox/releases/download/v$version/$zipName"
        packageSha256=$hash; releaseNotesUrl="https://github.com/Know5/Clipbox/releases/tag/v$version"
    }
    [IO.File]::WriteAllText((Join-Path $distRoot 'update-manifest.json'), ($update | ConvertTo-Json -Depth 5) + "`n", [Text.UTF8Encoding]::new($false))
    Copy-Item -LiteralPath (Join-Path $stage 'release-manifest.json') -Destination (Join-Path $native 'release-manifest.json')
    # Preserve this isolated staging directory for local inspection. It is
    # ignored by Git and is never reused by a later package operation.
    Write-Output "Package: $zip"
} finally { Pop-Location }
