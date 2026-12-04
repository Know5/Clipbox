param(
    [Parameter(Mandatory=$true)][string]$InputPath,
    [Parameter(Mandatory=$true)][string]$OutputPath
)
$ErrorActionPreference = 'Stop'
$repoRoot = Split-Path -Parent $PSScriptRoot
$raw = Get-Content -LiteralPath $InputPath -Raw -Encoding UTF8 | ConvertFrom-Json
if ($raw.shutdownVerified -ne $true -or $raw.buildSHA256 -notmatch '^[a-f0-9]{64}$') {
    throw 'Only a completed native acceptance report with a build hash can be exported.'
}
$metadata = [IO.File]::ReadAllText((Join-Path $repoRoot 'metadata.go'))
$version = [regex]::Match($metadata, 'appVersion\s*=\s*"([^"]+)"').Groups[1].Value
$executable = Join-Path $repoRoot 'dist/native/ClipBox.exe'
if (-not (Test-Path -LiteralPath $executable) -or (Get-FileHash -LiteralPath $executable -Algorithm SHA256).Hash -ne $raw.buildSHA256) {
    throw 'The report must match the current native executable. Rebuild and rerun acceptance before exporting.'
}
if ($raw.timingScope -notin @('dispatch-to-compositor','dispatch-to-render-only')) {
    throw 'Unknown timing scope.'
}
foreach ($sample in $raw.samples) {
    if ($sample.name -notmatch '^(hidden_before_reclaim|hidden_after_reclaim|list|4k_preview|settings_general|settings_storage|settings_tools|after_\d+_image_settings_cycles|hidden_after_all)$') {
        throw 'Unexpected scenario name; raw report was not exported.'
    }
}
function PublicMemory($sample) {
    [ordered]@{
        privateCommitMiB = [double]$sample.privateCommitMiB
        privateWorkingSetMiB = [double]$sample.privateWorkingSetMiB
        workingSetMiB = [double]$sample.workingSetMiB
    }
}
$processor = Get-CimInstance Win32_Processor | Select-Object -First 1
$os = Get-CimInstance Win32_OperatingSystem
$ocrEnabled = $raw.ocrMaxProcesses -gt 0
$report = [ordered]@{
    schemaVersion = 1
    appVersion = $version
    measuredOn = ([datetimeoffset]::Parse($raw.started)).ToString('yyyy-MM-dd')
    buildSHA256 = $raw.buildSHA256
    environment = [ordered]@{
        os = $os.Caption.Trim()
        osVersion = $os.Version
        architecture = 'windows/amd64'
        cpu = $processor.Name.Trim()
        logicalProcessors = [int]$processor.NumberOfLogicalProcessors
        toolchain = ((& go version) -replace '^go version ', '').Trim()
        renderer = 'MyGo native CPU renderer'
    }
    scenario = [ordered]@{
        data = '505 synthetic text entries, one 3840x2160 image, one 1200x360 OCR fixture'
        cycles = [int]$raw.cycleCount
        idleWorkingSetReclaim = [bool]$raw.idleTrim
        timingScope = $raw.timingScope
        activeMemorySampleIntervalMS = 10
        ocrProcessTreeSampleIntervalMS = 25
        idleCPUObservationSeconds = 5
        longIdleSampleCount = @($raw.longIdleSamples | Where-Object { $null -ne $_ }).Count
        ocrEnabled = $ocrEnabled
    }
    measurements = [ordered]@{
        samples = @($raw.samples | ForEach-Object { [ordered]@{ name=$_.name; memory=(PublicMemory $_.memory) } })
        warmShowMS = @($raw.warmShowMS | ForEach-Object { [double]$_ })
        reclaimedShowMS = @($raw.reclaimedShowMS | ForEach-Object { [double]$_ })
        searchMS = @($raw.searchMS | ForEach-Object { [double]$_ })
        scrollMS = @($raw.scrollMS | ForEach-Object { [double]$_ })
        activePeak = PublicMemory $raw.activePeak
        idleCPUPercentSingleCore = [double]$raw.idleCPUPercentSingleCore
        longIdleSamples = @($raw.longIdleSamples | Where-Object { $null -ne $_ } | ForEach-Object { PublicMemory $_ })
        ocr = if ($ocrEnabled) {
            [ordered]@{ durationMS=[double]$raw.ocrDurationMS; maxProcesses=[int]$raw.ocrMaxProcesses; processTreePeak=(PublicMemory $raw.ocrProcessTreePeak) }
        } else { $null }
    }
    shutdownVerified = [bool]$raw.shutdownVerified
}
$target = [IO.Path]::GetFullPath($OutputPath)
$directory = Split-Path -Parent $target
[IO.Directory]::CreateDirectory($directory) | Out-Null
[IO.File]::WriteAllText($target, ($report | ConvertTo-Json -Depth 10) + "`n", [Text.UTF8Encoding]::new($false))
Write-Output 'Exported public performance metrics; raw paths and runtime identifiers were omitted.'
