param([switch]$WithOCR)
$ErrorActionPreference = 'Stop'
$repoRoot = Split-Path -Parent $PSScriptRoot
$variables = @('CLIPBOX_APP_EXE','CLIPBOX_NATIVE_EXE','CLIPBOX_NATIVE_DATA','CLIPBOX_NATIVE_DEMO_DIR','CLIPBOX_NATIVE_FLOW_DIR','CLIPBOX_CONTROL_DIR','CLIPBOX_TEST_OCR','CLIPBOX_LAYOUT_EXE','CLIPBOX_AUDIT_DATA','CLIPBOX_AUDIT_OUTPUT')
$previous = @{}
foreach ($name in $variables) {
    $previous[$name] = [Environment]::GetEnvironmentVariable($name)
    [Environment]::SetEnvironmentVariable($name,$null)
}
Push-Location $repoRoot
try {
    # Local test stores and a fake OS-effect boundary. No windows are opened,
    # no keyboard events injected, no system clipboard or startup state changed.
    & go test -count=1 ./...
    if ($LASTEXITCODE -ne 0) { throw 'Go regression tests failed' }
    & go vet ./...
    if ($LASTEXITCODE -ne 0) { throw 'go vet failed' }
    if ($WithOCR) {
        $env:CLIPBOX_TEST_OCR='1'
        & go test -count=1 -run '^TestNativeOCRRecognizesSyntheticText$' -v ./internal/ocr
        if ($LASTEXITCODE -ne 0) { throw 'Windows OCR integration failed' }
    }
} finally {
    Pop-Location
    foreach ($name in $variables) { [Environment]::SetEnvironmentVariable($name,$previous[$name]) }
}
