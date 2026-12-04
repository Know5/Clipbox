param([int]$Cycles=100,[int]$IdleSeconds=60,[switch]$WithOCR,[switch]$NoCompositionWait)
$ErrorActionPreference='Stop'
$repoRoot=Split-Path -Parent $PSScriptRoot
Push-Location $repoRoot
$names=@('CLIPBOX_NATIVE_DEMO_DIR','CLIPBOX_NATIVE_DATA','CLIPBOX_NATIVE_EXE','CLIPBOX_NATIVE_REPORT','CLIPBOX_NATIVE_CYCLES','CLIPBOX_NATIVE_IDLE_SECONDS','CLIPBOX_TEST_OCR','CLIPBOX_NO_COMPOSITION_WAIT')
$previous=@{}
foreach($name in $names){$previous[$name]=[Environment]::GetEnvironmentVariable($name)}
try {
    & (Join-Path $PSScriptRoot 'build-native.ps1')
    $data=Join-Path $repoRoot ('build\native-acceptance\'+[guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $data -Force | Out-Null
    $env:CLIPBOX_NATIVE_DEMO_DIR=$data
    & go test -count=1 -run '^TestSeedNativeDemo$' .
    if($LASTEXITCODE -ne 0){throw 'Could not seed isolated history'}
    [Environment]::SetEnvironmentVariable('CLIPBOX_NATIVE_DEMO_DIR',$null)
    $env:CLIPBOX_NATIVE_DATA=$data
    & go test -count=1 -run '^TestSeedNativeOCRFixture$' .
    if($LASTEXITCODE -ne 0){throw 'Could not seed OCR fixture'}
    $env:CLIPBOX_NATIVE_EXE=Join-Path $repoRoot 'dist\native\ClipBox.exe'
    $env:CLIPBOX_NATIVE_REPORT=Join-Path $data 'performance.json'
    $env:CLIPBOX_NATIVE_CYCLES=[string]$Cycles
    $env:CLIPBOX_NATIVE_IDLE_SECONDS=[string]$IdleSeconds
    $env:CLIPBOX_TEST_OCR=if($WithOCR){'1'}else{'0'}
    $env:CLIPBOX_NO_COMPOSITION_WAIT=if($NoCompositionWait){'1'}else{'0'}
    & go test -count=1 -timeout 15m -run '^TestNativePerformanceAcceptance$' -v .
    if($LASTEXITCODE -ne 0){throw 'Native acceptance failed'}
    Write-Host "Report: $env:CLIPBOX_NATIVE_REPORT"
} finally {
    foreach($name in $names){[Environment]::SetEnvironmentVariable($name,$previous[$name])}
    Pop-Location
}
