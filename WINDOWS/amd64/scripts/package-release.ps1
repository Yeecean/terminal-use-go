# Builds the Windows release folder, notice files, zip and SHA-256.
param(
    [string]$OutDir = (Join-Path $PSScriptRoot "..\dist"),
    [string]$Version = "0.2.1-go.1"
)
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent (Split-Path -Parent (Split-Path -Parent $PSScriptRoot))
$stage = Join-Path $OutDir "terminal-use"
$licenses = Join-Path $stage "third_party_licenses"
New-Item -ItemType Directory -Path $stage, $licenses -Force | Out-Null

$env:CGO_ENABLED = '0'
Push-Location $root
try {
    go build -trimpath -o (Join-Path $stage 'terminal-use.exe') ./WINDOWS/amd64/src/cmd/terminal-use
    if ($LASTEXITCODE -ne 0) { throw 'go build failed' }
    $built = (& (Join-Path $stage 'terminal-use.exe') --version)
    if ($built.Trim() -ne $Version) { throw "exe version $built does not match $Version" }
    $modules = go list -deps -f '{{if .Module}}{{if not .Module.Main}}{{.Module.Path}}|{{.Module.Version}}|{{.Module.Dir}}{{end}}{{end}}' ./WINDOWS/amd64/src/cmd/terminal-use
    if ($LASTEXITCODE -ne 0) { throw 'go list failed' }
} finally {
    Pop-Location
}

Copy-Item (Join-Path $root 'README.md'), (Join-Path $root 'LICENSE'), (Join-Path $root 'NOTICE') -Destination $stage
Copy-Item (Join-Path $root 'skills') -Destination $stage -Recurse

$rows = foreach ($line in ($modules | Sort-Object -Unique)) {
    if (-not $line) { continue }
    $modulePath, $moduleVersion, $dir = $line.Split('|')
    if (-not $dir) { continue }
    $target = Join-Path $licenses $modulePath
    New-Item -ItemType Directory -Path $target -Force | Out-Null
    $copied = @()
    foreach ($name in @('LICENSE', 'LICENSE.txt', 'LICENSE.md', 'COPYING', 'NOTICE')) {
        $source = Join-Path $dir $name
        if (Test-Path -LiteralPath $source) {
            $label = if ($modulePath -eq 'tuios.dev/vt') { "$name (patched local copy)" } else { $name }
            Copy-Item -LiteralPath $source -Destination (Join-Path $target (($name -replace '\.md$', '') + '.txt'))
            $copied += $label
        }
    }
    if ($copied.Count -eq 0) { throw "no license file found for $modulePath" }
    $shown = if ($modulePath -eq 'tuios.dev/vt') { "$moduleVersion (third_party/tuios-vt)" } else { $moduleVersion }
    "| $modulePath | $shown | $($copied -join ', ') |"
}

$text = @(
    '# Third-party notices',
    '',
    'Generated from the modules linked into terminal-use.exe. Full texts are under',
    '`third_party_licenses/<module>/`. Go Mono font licensing and the runtime CJK',
    'font are described in `NOTICE`.',
    '',
    '| Component | Version | License files |',
    '| --- | --- | --- |'
) + $rows
[IO.File]::WriteAllText((Join-Path $stage 'THIRD_PARTY_NOTICES.md'), ($text -join "`n") + "`n", (New-Object System.Text.UTF8Encoding($false)))

$zip = Join-Path $OutDir "terminal-use-$Version-windows-amd64.zip"
Compress-Archive -Path $stage -DestinationPath $zip -CompressionLevel Optimal
$hash = (Get-FileHash -Algorithm SHA256 -LiteralPath $zip).Hash.ToLower()
[IO.File]::WriteAllText("$zip.sha256", "$hash  terminal-use-$Version-windows-amd64.zip`n", (New-Object System.Text.UTF8Encoding($false)))
"release=$zip"
"sha256=$hash"
