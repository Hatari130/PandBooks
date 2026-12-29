[CmdletBinding()]
param(
    [switch]$TestOnly,
    [switch]$Race,
    [switch]$Edge,
    [switch]$Scan,
    [switch]$Desktop,
    [switch]$Benchmark,
    [string[]]$PdfPaths = @(),
    [string]$PdfBaseline = '',
    [ValidatePattern('^(?:幕间|PandBooks)(?:-[a-zA-Z0-9]+)*$')]
    [string]$OutputName = '幕间'
)

$ErrorActionPreference = 'Stop'
$project = Split-Path -Parent $PSScriptRoot
$priorCgo = $env:CGO_ENABLED
$priorPdfs = $env:PANDBOOKS_TEST_PDFS
$priorBaseline = $env:PANDBOOKS_PDF_BASELINE
$priorScan = $env:PANDBOOKS_TEST_SCAN

function Invoke-CheckedCommand {
    param([string]$Program, [string[]]$Arguments)
    Write-Host ("+ " + $Program + " " + ($Arguments -join ' '))
    & $Program @Arguments
    if ($LASTEXITCODE -ne 0) { throw "$Program failed (exit $LASTEXITCODE)" }
}

# Resolve caller-relative paths before entering the project directory.
$pdfs = @(
    foreach ($entry in $PdfPaths) {
        $item = Get-Item -LiteralPath $entry
        if ($item.PSIsContainer) {
            Get-ChildItem -LiteralPath $item.FullName -Filter '*.pdf' -File | Sort-Object Name | Select-Object -ExpandProperty FullName
        } elseif ($item.Extension -eq '.pdf') {
            $item.FullName
        } else {
            throw "Expected a PDF or a directory: $entry"
        }
    }
)
if ($PdfPaths.Count -gt 0 -and $pdfs.Count -eq 0) { throw 'The supplied directories contain no PDFs.' }
if ($PdfBaseline) {
    if ($pdfs.Count -eq 0) { throw 'Provide -PdfPaths with -PdfBaseline.' }
    $baseline = Get-Item -LiteralPath $PdfBaseline
    if ($baseline.PSIsContainer) { throw 'Expected a JSON baseline file.' }
    # Catch unrelated files in scan directories before building or launching Edge.
    $expectedPdfs = @([IO.File]::ReadAllText($baseline.FullName) | ConvertFrom-Json)
    if ($expectedPdfs.Count -ne $pdfs.Count) {
        throw "Baseline covers $($expectedPdfs.Count) PDFs, received $($pdfs.Count). Pass the original files in order using -PdfPaths instead of a mixed directory."
    }
}

Push-Location -LiteralPath $project
try {
    $env:CGO_ENABLED = '0'
    $env:PANDBOOKS_TEST_PDFS = $null
    $env:PANDBOOKS_PDF_BASELINE = $null
    $env:PANDBOOKS_TEST_SCAN = $null
    foreach ($js in (Get-ChildItem -LiteralPath 'internal/ui' -File -Filter 'catalog_*.js')) {
        Invoke-CheckedCommand 'node' @('--check', $js.FullName)
    }
    foreach ($js in (Get-ChildItem -LiteralPath 'web' -File -Filter '*.js')) {
        Invoke-CheckedCommand 'node' @('--check', $js.FullName)
    }
    Invoke-CheckedCommand 'node' @('scripts/plugin-catalog.mjs', '--check')
    Invoke-CheckedCommand 'node' @('--check', 'scripts/build-icons.cjs')
    foreach ($js in (Get-ChildItem -LiteralPath 'plugin-packages/v1' -File -Filter '*.mjs')) {
        Invoke-CheckedCommand 'node' @('--check', $js.FullName)
    }
    $suites = @(Get-ChildItem -LiteralPath 'tests' -File -Filter '*.test.mjs' | Select-Object -ExpandProperty FullName)
    if ($suites.Count -eq 0) { throw 'No JS test suites found' }
    Invoke-CheckedCommand 'node' (@('--test', '--test-reporter=spec') + $suites)
    Invoke-CheckedCommand 'go' @('test', '-count=1', './...')
    Invoke-CheckedCommand 'go' @('vet', './...')
    if ($Race) {
        $env:CGO_ENABLED = '1'
        Invoke-CheckedCommand 'go' @('test', '-p', '1', '-count=1', '-race', './...')
        $env:CGO_ENABLED = '0'
    }
    if ($Benchmark) {
        Invoke-CheckedCommand 'go' @('test', '-run', '^TestStatusOnlyReturnsChangedBooks$', '-v', '-bench', '^BenchmarkTranslateStatus$', '-benchmem', './internal/server')
        Invoke-CheckedCommand 'go' @('test', '-run', '^TestGlossaryQAUsesCommittedChapters$', '-v', '-bench', '^BenchmarkGlossaryQA$', '-benchmem', './internal/translator')
    }
    if ($Edge -or $Scan -or $pdfs.Count -gt 0) {
        if ($Scan) { $env:PANDBOOKS_TEST_SCAN = '1' }
        $env:PANDBOOKS_TEST_PDFS = $pdfs -join [IO.Path]::PathSeparator
        if ($PdfBaseline) { $env:PANDBOOKS_PDF_BASELINE = $baseline.FullName }
        Invoke-CheckedCommand 'go' @('test', '-tags', 'integration', '-v', '-count=1', '-run', '^TestEdge', '-timeout', '30m', './internal/server')
    }
    if ($Desktop) {
        Invoke-CheckedCommand 'go' @('test', '-tags', 'integration', '-v', '-count=1', '-run', '^TestCatalogProfile$', '-timeout', '3m', './internal/ui')
        Invoke-CheckedCommand 'go' @('test', '-tags', 'integration', '-v', '-count=1', '-run', '^TestDesktopStartup$', '-timeout', '2m', './cmd/bookpress')
    }
    if (-not $TestOnly) {
        $outDir = Join-Path $project 'dist'
        New-Item -ItemType Directory -Path $outDir -Force | Out-Null
        $file = "$OutputName.exe"
        $binary = Join-Path $outDir $file
        Invoke-CheckedCommand 'go' @('build', '-trimpath', '-buildvcs=false', '-ldflags', '-H windowsgui -s -w', '-o', $binary, './cmd/bookpress')
        if ($Desktop) {
            Write-Host 'Checking the packaged WebView2 reader'
            & $binary --self-test | Out-Host
            if ($LASTEXITCODE -ne 0) { throw "Desktop self-test failed ($LASTEXITCODE)" }
        }
        $digest = (Get-FileHash -Algorithm SHA256 -LiteralPath $binary).Hash.ToLowerInvariant()
        $checksum = Join-Path $outDir "$OutputName.sha256"
        [IO.File]::WriteAllText($checksum, "$digest  $file" + [Environment]::NewLine, [Text.UTF8Encoding]::new($false))
        Write-Host "Built $binary"
        Write-Host "SHA256 $digest"
    }
} finally {
    $env:CGO_ENABLED = $priorCgo
    $env:PANDBOOKS_TEST_PDFS = $priorPdfs
    $env:PANDBOOKS_PDF_BASELINE = $priorBaseline
    $env:PANDBOOKS_TEST_SCAN = $priorScan
    Pop-Location
}
