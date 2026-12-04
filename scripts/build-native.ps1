param([switch]$Verify)
$ErrorActionPreference = 'Stop'
$repoRoot = Split-Path -Parent $PSScriptRoot
Push-Location $repoRoot
try {
    if ($Verify) {
        & go test -count=1 ./...
        if ($LASTEXITCODE -ne 0) { throw 'Go tests failed' }
        & go vet ./...
        if ($LASTEXITCODE -ne 0) { throw 'go vet failed' }
    }
    $output = Join-Path $repoRoot 'dist\native'
    New-Item -ItemType Directory -Force -Path $output | Out-Null
    & go run github.com/tc-hib/go-winres@v0.3.3 make --in build/windows/native-resources.json --arch amd64 --out rsrc
    if ($LASTEXITCODE -ne 0) { throw 'Windows icon/manifest build failed' }
    & go build -trimpath '-ldflags=-s -w -H windowsgui' -o (Join-Path $output 'ClipBox-ocr.exe') ./cmd/clipbox-ocr
    if ($LASTEXITCODE -ne 0) { throw 'OCR helper build failed' }
    & go build -trimpath '-ldflags=-s -w -H windowsgui' -o (Join-Path $output 'ClipBox.exe') .
    if ($LASTEXITCODE -ne 0) { throw 'Native build failed' }
    # Packaging uses a new staging directory and an explicit public file list.
    # Existing files under dist/native are never implicitly included in a ZIP.
    Get-ChildItem -LiteralPath $output -Filter '*.exe' | Get-FileHash -Algorithm SHA256 | Format-Table
} finally { Pop-Location }
