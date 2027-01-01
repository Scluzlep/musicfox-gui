param(
    [Parameter(Mandatory = $true)][ValidateSet('windows', 'android')][string]$Platform,
    [Parameter(Mandatory = $true)][string]$Arch,
    [Parameter(Mandatory = $true)][string]$OutDir
)

$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.IO.Compression.FileSystem

$repoRoot = Split-Path -Parent $PSScriptRoot
$manifestPath = Join-Path $PSScriptRoot 'bass_manifest.json'
$manifest = Get-Content -LiteralPath $manifestPath -Raw | ConvertFrom-Json
$cacheDir = Join-Path $repoRoot 'dist\bass-sdk'

New-Item -ItemType Directory -Force -Path $cacheDir, $OutDir | Out-Null

function Get-FileSha256Lower {
    param([Parameter(Mandatory = $true)][string]$Path)
    return (Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash.ToLowerInvariant()
}

function Ensure-BassArchive {
    param([Parameter(Mandatory = $true)][string]$Name)
    $entry = $manifest.archives.$Name
    if (-not $entry) {
        throw "Archive '$Name' not found in bass_manifest.json"
    }
    $expected = $entry.sha256.ToLowerInvariant()
    $dest = Join-Path $cacheDir $Name
    if (Test-Path -LiteralPath $dest) {
        $actual = Get-FileSha256Lower -Path $dest
        if ($actual -eq $expected) {
            Write-Host "Using verified cached $Name"
            return $dest
        }
        Write-Warning "Cached $Name hash mismatch (got $actual, want $expected); re-downloading"
        Remove-Item -LiteralPath $dest -Force
    }
    $tmp = "$dest.tmp"
    $ok = $false
    foreach ($url in $entry.urls) {
        try {
            Write-Host "Downloading $url..."
            if (Test-Path -LiteralPath $tmp) { Remove-Item -LiteralPath $tmp -Force }
            Invoke-WebRequest -Uri $url -OutFile $tmp -UseBasicParsing -TimeoutSec 120
            $actual = Get-FileSha256Lower -Path $tmp
            if ($actual -eq $expected) {
                Move-Item -LiteralPath $tmp -Destination $dest -Force
                Write-Host "Verified $Name ($actual)"
                $ok = $true
                break
            }
            Write-Warning "SHA-256 mismatch for $url (got $actual, expected $expected)"
            Remove-Item -LiteralPath $tmp -Force -ErrorAction SilentlyContinue
        }
        catch {
            Write-Warning "Download failed from $url : $_"
            Remove-Item -LiteralPath $tmp -Force -ErrorAction SilentlyContinue
        }
    }
    if (-not $ok) {
        throw "Failed to fetch and verify $Name"
    }
    return $dest
}

function Extract-ZipMember {
    param(
        [Parameter(Mandatory = $true)][string]$ZipPath,
        [Parameter(Mandatory = $true)][string]$Member,
        [Parameter(Mandatory = $true)][string]$DestPath
    )
    $zip = [System.IO.Compression.ZipFile]::OpenRead($ZipPath)
    try {
        $normMember = $Member.Replace('\', '/')
        $entry = $zip.Entries | Where-Object { $_.FullName.Replace('\', '/') -eq $normMember } | Select-Object -First 1
        if (-not $entry) {
            throw "Entry '$Member' not found in $ZipPath"
        }
        [System.IO.Compression.ZipFileExtensions]::ExtractToFile($entry, $DestPath, $true)
    }
    finally {
        $zip.Dispose()
    }
}

if ($Platform -eq 'windows') {
    if ($Arch -notin @('amd64', 'x86_64', 'x64')) {
        throw "Unsupported Windows arch: $Arch"
    }
    $bassZip = Ensure-BassArchive -Name 'bass24.zip'
    $flacZip = Ensure-BassArchive -Name 'bassflac24.zip'
    Extract-ZipMember -ZipPath $bassZip -Member 'x64/bass.dll' -DestPath (Join-Path $OutDir 'bass.dll')
    Extract-ZipMember -ZipPath $flacZip -Member 'x64/bassflac.dll' -DestPath (Join-Path $OutDir 'bassflac.dll')
}
elseif ($Platform -eq 'android') {
    if ($Arch -notin @('arm64-v8a', 'armeabi-v7a', 'x86', 'x86_64')) {
        throw "Unsupported Android ABI: $Arch"
    }
    $bassZip = Ensure-BassArchive -Name 'bass24-android.zip'
    $flacZip = Ensure-BassArchive -Name 'bassflac24-android.zip'
    Extract-ZipMember -ZipPath $bassZip -Member "libs/$Arch/libbass.so" -DestPath (Join-Path $OutDir 'libbass.so')
    Extract-ZipMember -ZipPath $flacZip -Member "libs/$Arch/libbassflac.so" -DestPath (Join-Path $OutDir 'libbassflac.so')
}
