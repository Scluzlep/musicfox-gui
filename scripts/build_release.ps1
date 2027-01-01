param(
    [string]$Version = "v3.2.1"
)

$ErrorActionPreference = "Stop"

Add-Type -AssemblyName System.IO.Compression
Add-Type -AssemblyName System.IO.Compression.FileSystem

function Invoke-GoBuild {
    param(
        [Parameter(Mandatory = $true)][string[]]$Arguments
    )
    & go @Arguments
    if ($LASTEXITCODE -ne 0) {
        throw "go $($Arguments -join ' ') failed with exit code $LASTEXITCODE"
    }
}

function New-ZipFromDirectory {
    param(
        [Parameter(Mandatory = $true)][string]$SourceDir,
        [Parameter(Mandatory = $true)][string]$ZipPath
    )
    $resolvedRoot = (Resolve-Path -LiteralPath $SourceDir).Path.TrimEnd('\', '/') + [System.IO.Path]::DirectorySeparatorChar
    if (Test-Path -LiteralPath $ZipPath) {
        Remove-Item -LiteralPath $ZipPath -Force
    }
    $archive = [System.IO.Compression.ZipFile]::Open($ZipPath, [System.IO.Compression.ZipArchiveMode]::Create)
    try {
        foreach ($dir in (Get-ChildItem -LiteralPath $SourceDir -Recurse -Directory | Sort-Object FullName)) {
            $hasChildren = (Get-ChildItem -LiteralPath $dir.FullName -Force | Measure-Object).Count -gt 0
            if (-not $hasChildren) {
                $entryName = $dir.FullName.Substring($resolvedRoot.Length).Replace('\', '/').TrimEnd('/') + '/'
                $null = $archive.CreateEntry($entryName)
            }
        }
        foreach ($file in (Get-ChildItem -LiteralPath $SourceDir -Recurse -File | Sort-Object FullName)) {
            $entryName = $file.FullName.Substring($resolvedRoot.Length).Replace('\', '/')
            $null = [System.IO.Compression.ZipFileExtensions]::CreateEntryFromFile(
                $archive,
                $file.FullName,
                $entryName,
                [System.IO.Compression.CompressionLevel]::Optimal
            )
        }
    }
    finally {
        $archive.Dispose()
    }
}

$repoRoot = Split-Path -Parent $PSScriptRoot
Push-Location $repoRoot
try {
    if (-not (Get-Command go -ErrorAction SilentlyContinue) -and (Test-Path "D:\Program Files\Go\bin\go.exe")) {
        $env:Path = "D:\Program Files\Go\bin;$env:Path"
    }
    $env:CGO_ENABLED = "0"
    $env:GOOS = "windows"
    $env:GOARCH = "amd64"

    $distDir = Join-Path $repoRoot "dist"
    $appDir = Join-Path $distDir "app"
    $portableDir = Join-Path $distDir "portable"

    if (Test-Path -LiteralPath $appDir) {
        Remove-Item -LiteralPath $appDir -Recurse -Force
    }
    if (Test-Path -LiteralPath $portableDir) {
        Remove-Item -LiteralPath $portableDir -Recurse -Force
    }
    New-Item -ItemType Directory -Force -Path $appDir, $portableDir | Out-Null

    $cleanVer = $Version.Trim().TrimStart('v', 'V')
    if ([string]::IsNullOrWhiteSpace($cleanVer)) {
        throw "Version cannot be empty"
    }

    Write-Host "Generating Windows resource files..."
    Invoke-GoBuild -Arguments @("run", "./scripts/gen_rsrc.go", "-version", $cleanVer)

    Write-Host "Building MusicFox application binaries..."
    Invoke-GoBuild -Arguments @("build", "-trimpath", "-ldflags=-s -w -H=windowsgui -X github.com/Scluzlep/musicfox-gui/internal/config.AppVersion=$cleanVer", "-o", (Join-Path $appDir "MusicFox.exe"), "./cmd/musicfox")
    Invoke-GoBuild -Arguments @("build", "-trimpath", "-ldflags=-s -w -H=windowsgui -X github.com/Scluzlep/musicfox-gui/internal/config.AppVersion=$cleanVer", "-o", (Join-Path $appDir "musicfox-core.exe"), "./cmd/musicfox-core")
    Invoke-GoBuild -Arguments @("build", "-trimpath", "-ldflags=-s -w -H=windowsgui -X github.com/Scluzlep/musicfox-gui/internal/config.AppVersion=$cleanVer", "-tags", "noopengl", "-o", (Join-Path $appDir "musicfox-ui.exe"), "./cmd/musicfox-ui")
    Invoke-GoBuild -Arguments @("build", "-trimpath", "-ldflags=-s -w -X github.com/Scluzlep/musicfox-gui/internal/config.AppVersion=$cleanVer", "-o", (Join-Path $appDir "musicfox-ctl.exe"), "./cmd/musicfox-ctl")
    Write-Host "Staging verified official BASS & BASSFLAC runtime libraries for windows/amd64..."
    & (Join-Path $PSScriptRoot "fetch_bass.ps1") -Platform windows -Arch amd64 -OutDir (Join-Path $appDir "lib")
    Copy-Item -LiteralPath (Join-Path $repoRoot "README.md") -Destination (Join-Path $appDir "README.md") -Force
    Copy-Item -LiteralPath (Join-Path $repoRoot "THIRD_PARTY_NOTICES.txt") -Destination (Join-Path $appDir "THIRD_PARTY_NOTICES.txt") -Force

    $setupOut = Join-Path $distDir "MusicFox-$Version-windows-amd64-Setup.exe"
    $portableOut = Join-Path $distDir "MusicFox-$Version-windows-amd64-Portable.zip"
    $payloadZip = Join-Path $repoRoot "cmd\musicfox-setup\payload.zip"

    $payloadBackup = [System.IO.File]::ReadAllBytes($payloadZip)
    try {
        Write-Host "Packing embedded installer payload..."
        New-ZipFromDirectory -SourceDir $appDir -ZipPath $payloadZip

        Write-Host "Building $setupOut..."
        Invoke-GoBuild -Arguments @("build", "-trimpath", "-tags", "noopengl", "-ldflags=-s -w -H=windowsgui -X github.com/Scluzlep/musicfox-gui/internal/config.AppVersion=$cleanVer", "-o", $setupOut, "./cmd/musicfox-setup")
    }
    finally {
        [System.IO.File]::WriteAllBytes($payloadZip, $payloadBackup)
    }

    Write-Host "Staging portable package..."
    Copy-Item -Path (Join-Path $appDir "*") -Destination $portableDir -Recurse -Force
    New-Item -ItemType File -Force -Path (Join-Path $portableDir "portable.mode") | Out-Null
    New-Item -ItemType Directory -Force -Path (Join-Path $portableDir "cache") | Out-Null

    Write-Host "Building $portableOut..."
    New-ZipFromDirectory -SourceDir $portableDir -ZipPath $portableOut

    Write-Host "Release artifacts ready:"
    Get-Item -LiteralPath $setupOut, $portableOut | Select-Object Name, Length
}
finally {
    Pop-Location
}
