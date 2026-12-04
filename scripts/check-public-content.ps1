param([switch]$Staged)
$ErrorActionPreference = 'Stop'
$repoRoot = Split-Path -Parent $PSScriptRoot
Push-Location $repoRoot
try {
    $paths = if ($Staged) {
        @(& git -c core.quotepath=false diff --cached --name-only --diff-filter=ACMR)
    } else {
        @(& git -c core.quotepath=false ls-files --cached --others --exclude-standard)
    }
    if ($LASTEXITCODE -ne 0) { throw 'Could not enumerate repository files' }
    $issues = [Collections.Generic.List[string]]::new()
    $checked = 0
    foreach ($relativePath in ($paths | Sort-Object -Unique)) {
        if ([string]::IsNullOrWhiteSpace($relativePath)) { continue }
        $path = Join-Path $repoRoot $relativePath
        if (-not $Staged -and -not (Test-Path -LiteralPath $path -PathType Leaf)) { continue }
        if ($relativePath -match '(?i)(^|/)(\.env(?:\..*)?|clipbox\.db(?:-.*)?)$' -and $relativePath -notmatch '\.env\.example$') {
            $issues.Add("$relativePath : local configuration or history file")
            continue
        }
        if ($relativePath -match '(?i)\.(db(?:-.*)?|sqlite3?|log|exe|dll|pdb|zip|pfx|p12|pem|key|bak|test)$') {
            $issues.Add("$relativePath : runtime data, secret or generated binary")
            continue
        }
        if ($relativePath -match '(?i)\.(png|ico)$') { continue }
        $content = if ($Staged) {
            (& git show ":$relativePath") -join "`n"
        } else {
            [IO.File]::ReadAllText($path, [Text.Encoding]::UTF8)
        }
        if ($Staged -and $LASTEXITCODE -ne 0) { throw "Could not inspect staged file: $relativePath" }
        $checked++
        $rules = [ordered]@{
            'private key' = '-----BEGIN (?:RSA |EC |OPENSSH )?PRIVATE KEY-----'
            'access token' = '\b(?:ghp_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{40,}|sk-[A-Za-z0-9_-]{30,})\b'
            'machine identifier' = '(?i)\b(?:DESKTOP|LAPTOP)-[A-Z0-9]{5,}\b|S-1-5-21-\d+-\d+-\d+-\d+'
        }
        foreach ($rule in $rules.GetEnumerator()) {
            if ([regex]::IsMatch($content, $rule.Value)) { $issues.Add("$relativePath : $($rule.Key)") }
        }
        foreach ($match in [regex]::Matches($content, '(?i)[a-z]:[\\/]+Users[\\/]+([a-z0-9][a-z0-9._-]*)|/(?:Users|home)/([a-z0-9][a-z0-9._-]*)')) {
            $account = if ($match.Groups[1].Success) { $match.Groups[1].Value } else { $match.Groups[2].Value }
            if ($account -notmatch '^(?i:user|demo|test|tester|public|default|example)$') {
                $issues.Add("$relativePath : personal home directory")
                break
            }
        }
        foreach ($match in [regex]::Matches($content, '(?i)\b[a-z0-9_.+-]+@([a-z0-9.-]+\.[a-z]{2,})\b')) {
            if ($match.Groups[1].Value -notmatch '^(?i:example\.(?:com|org|net)|users\.noreply\.github\.com)$') {
                $issues.Add("$relativePath : non-example email address")
                break
            }
        }
        if ($relativePath -match '^performance/.*\.json$') {
            $report = $content | ConvertFrom-Json
            if ($report.schemaVersion -ne 1 -or -not $report.appVersion -or -not $report.measurements) {
                $issues.Add("$relativePath : use export-performance.ps1 before publishing a report")
            }
            if ($content -match '(?i)"(?:executable|pid|hwnd|runtime|sourceTitle|sourcePath|query|startupCommand)"\s*:') {
                $issues.Add("$relativePath : raw runtime metadata in public performance data")
            }
        }
    }
    if ($issues.Count) {
        # Report locations and categories only, never the matched private value.
        $issues | Sort-Object -Unique | ForEach-Object { Write-Output $_ }
        throw 'Public content check failed. Review and remove the listed data before publishing.'
    }
    Write-Output "Public content check passed ($checked text files)."
} finally { Pop-Location }
