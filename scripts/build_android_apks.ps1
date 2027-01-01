param(
    [string]$Version = "",
    [switch]$AllowEphemeralKey
)

$ErrorActionPreference = 'Stop'

$repoRoot = Split-Path -Parent $PSScriptRoot
Set-Location $repoRoot

if ([string]::IsNullOrWhiteSpace($Version)) {
    $verRaw = Get-Content (Join-Path $repoRoot 'internal\config\version.go') -Raw
    if ($verRaw -match 'var\s+AppVersion\s*=\s*"([^"]+)"') {
        $Version = "v$($Matches[1])"
    } else {
        throw "Could not parse AppVersion from internal/config/version.go"
    }
}
if (-not $Version.StartsWith('v')) {
    $Version = "v$Version"
}
$verNoV = $Version.TrimStart('v')
if ($verNoV -notmatch '^(\d+)\.(\d+)\.(\d+)') {
    throw "Expected semantic version X.Y.Z, got '$Version'"
}
$versionCode = ([int]$Matches[1] * 10000000) + ([int]$Matches[2] * 100000) + ([int]$Matches[3] * 1000)

$sdkCandidates = @(
    $env:ANDROID_HOME,
    $env:ANDROID_SDK_ROOT,
    'D:\Androidsdk',
    "$env:LOCALAPPDATA\Android\Sdk",
    'C:\Android\Sdk'
) | Where-Object { $_ -and (Test-Path $_) }
$sdkRoot = $sdkCandidates | Select-Object -First 1
if (-not $sdkRoot) {
    throw "Android SDK not found. Set ANDROID_HOME or ANDROID_SDK_ROOT."
}
$env:ANDROID_HOME = $sdkRoot
$env:ANDROID_SDK_ROOT = $sdkRoot

$ndkDir = Join-Path $sdkRoot 'ndk\28.2.13676358'
if (-not (Test-Path $ndkDir)) {
    $ndkDir = Get-ChildItem (Join-Path $sdkRoot 'ndk') -Directory |
        Sort-Object Name -Descending |
        Select-Object -First 1 -ExpandProperty FullName
}
if (-not $ndkDir) {
    throw "Android NDK not found under $sdkRoot\ndk"
}
$ndkBin = Join-Path $ndkDir 'toolchains\llvm\prebuilt\windows-x86_64\bin'
$llvmReadobj = Join-Path $ndkBin 'llvm-readobj.exe'
if (-not (Test-Path $llvmReadobj)) {
    throw "llvm-readobj.exe not found in $ndkBin"
}

$btDir = Get-ChildItem (Join-Path $sdkRoot 'build-tools') -Directory |
    Sort-Object Name -Descending |
    Select-Object -First 1 -ExpandProperty FullName
if (-not $btDir) {
    throw "Android build-tools not found under $sdkRoot\build-tools"
}
$zipalign = Join-Path $btDir 'zipalign.exe'
$apksigner = Join-Path $btDir 'apksigner.bat'
if (-not (Test-Path $apksigner)) {
    $apksigner = Join-Path $btDir 'apksigner.exe'
}
$aapt2 = Join-Path $btDir 'aapt2.exe'
foreach ($tool in @($zipalign, $apksigner, $aapt2)) {
    if (-not (Test-Path $tool)) {
        throw "Required Android build-tool missing: $tool"
    }
}

$jniLibsDir = Join-Path $repoRoot 'android\app\src\main\jniLibs'
$assetsDir = Join-Path $repoRoot 'android\app\src\main\assets'
if (Test-Path $assetsDir) {
    Remove-Item -LiteralPath $assetsDir -Recurse -Force
}
New-Item -ItemType Directory -Force -Path $assetsDir | Out-Null
Copy-Item -LiteralPath (Join-Path $repoRoot 'THIRD_PARTY_NOTICES.txt') -Destination (Join-Path $assetsDir 'THIRD_PARTY_NOTICES.txt') -Force
$abis = @(
    @{ Name = 'arm64-v8a';   GoArch = 'arm64'; GoArm = '';  Triple = 'aarch64-linux-android28' },
    @{ Name = 'armeabi-v7a'; GoArch = 'arm';   GoArm = '7'; Triple = 'armv7a-linux-androideabi28' },
    @{ Name = 'x86';         GoArch = '386';   GoArm = '';  Triple = 'i686-linux-android28' },
    @{ Name = 'x86_64';      GoArch = 'amd64'; GoArm = '';  Triple = 'x86_64-linux-android28' }
)

Write-Host "==> Building MusicFox Android $Version (versionName=$verNoV versionCode=$versionCode)"

$ldflags = "-s -w -X github.com/Scluzlep/musicfox-gui/internal/config.AppVersion=$verNoV"
$savedEnv = @{
    CGO_ENABLED = $env:CGO_ENABLED
    GOOS        = $env:GOOS
    GOARCH      = $env:GOARCH
    GOARM       = $env:GOARM
    CC          = $env:CC
    CXX         = $env:CXX
    CGO_LDFLAGS = $env:CGO_LDFLAGS
}

if (Test-Path $jniLibsDir) {
    Remove-Item -LiteralPath $jniLibsDir -Recurse -Force
}
try {
    foreach ($abi in $abis) {
        Write-Host "==> Compiling libgio.so for $($abi.Name)"
        $outDir = Join-Path $jniLibsDir $abi.Name
        New-Item -ItemType Directory -Force -Path $outDir | Out-Null
        $outSo = Join-Path $outDir 'libgio.so'
        $outHeader = Join-Path $outDir 'libgio.h'

        $env:CGO_ENABLED = '1'
        $env:GOOS = 'android'
        $env:GOARCH = $abi.GoArch
        $env:GOARM = $abi.GoArm
        $env:CC = Join-Path $ndkBin "$($abi.Triple)-clang.cmd"
        $env:CXX = Join-Path $ndkBin "$($abi.Triple)-clang++.cmd"
        $env:CGO_LDFLAGS = '-static-libstdc++ -Wl,-z,max-page-size=16384'

        go build -buildmode=c-shared -trimpath -ldflags $ldflags -o $outSo ./cmd/musicfox-android
        if ($LASTEXITCODE -ne 0) {
            throw "go build failed for $($abi.Name)"
        }
        Remove-Item -LiteralPath $outHeader -Force -ErrorAction SilentlyContinue

        $phOut = (& $llvmReadobj --program-headers $outSo) -join "`n"
        if ($LASTEXITCODE -ne 0) {
            throw "llvm-readobj --program-headers failed on $outSo"
        }
        $ptLoads = [regex]::Matches($phOut, '(?s)ProgramHeader\s*\{\s*Type:\s*PT_LOAD\b.*?\n\s*\}')
        if ($ptLoads.Count -eq 0) {
            throw "No PT_LOAD segments found in $outSo"
        }
        foreach ($m in $ptLoads) {
            if ($m.Value -notmatch 'Alignment:\s*16384\b') {
                throw "ELF 16KB page alignment check failed in $($abi.Name):`n$($m.Value)"
            }
        }

        $nlOut = (& $llvmReadobj --needed-libs $outSo) -join "`n"
        if ($LASTEXITCODE -ne 0) {
            throw "llvm-readobj --needed-libs failed on $outSo"
        }
        if ($nlOut -match 'libc\+\+_shared\.so') {
            throw "Unexpected dynamic libc++_shared.so dependency in $($abi.Name)"
        }

        Write-Host "==> Staging verified official BASS & BASSFLAC libraries for $($abi.Name)"
        & (Join-Path $PSScriptRoot 'fetch_bass.ps1') -Platform android -Arch $abi.Name -OutDir $outDir
        foreach ($bassLib in @('libbass.so', 'libbassflac.so')) {
            $bp = Join-Path $outDir $bassLib
            $bph = (& $llvmReadobj --program-headers $bp) -join "`n"
            if ($LASTEXITCODE -ne 0) { throw "llvm-readobj failed on $bp" }
            $bLoads = [regex]::Matches($bph, '(?s)ProgramHeader\s*\{\s*Type:\s*PT_LOAD\b.*?\n\s*\}')
            foreach ($bm in $bLoads) {
                if ($bm.Value -notmatch 'Alignment:\s*16384\b') {
                    throw "ELF 16KB page alignment check failed in $($abi.Name)/$bassLib"
                }
            }
        }
    }
}
finally {
    foreach ($k in $savedEnv.Keys) {
        [Environment]::SetEnvironmentVariable($k, $savedEnv[$k], 'Process')
    }
}

$env:MUSICFOX_VERSION_NAME = $verNoV
$env:MUSICFOX_VERSION_CODE = "$versionCode"

$javaOptsSaved = $env:JAVA_TOOL_OPTIONS
$hasProxyEnv = -not [string]::IsNullOrWhiteSpace($env:HTTP_PROXY) -or -not [string]::IsNullOrWhiteSpace($env:HTTPS_PROXY) -or -not [string]::IsNullOrWhiteSpace($env:ALL_PROXY)
if ([string]::IsNullOrWhiteSpace($env:JAVA_TOOL_OPTIONS) -and -not $hasProxyEnv) {
    try {
        $probe = [System.Net.Sockets.TcpClient]::new()
        $ar = $probe.BeginConnect('127.0.0.1', 7897, $null, $null)
        if ($ar.AsyncWaitHandle.WaitOne(250) -and $probe.Connected) {
            $env:JAVA_TOOL_OPTIONS = '-Dhttp.proxyHost=127.0.0.1 -Dhttp.proxyPort=7897 -Dhttps.proxyHost=127.0.0.1 -Dhttps.proxyPort=7897'
        }
        $probe.Close()
    } catch {}
}

Push-Location (Join-Path $repoRoot 'android')
try {
    Write-Host "==> Running Gradle assembleRelease"
    & .\gradlew.bat --no-daemon assembleRelease --console=plain
    if ($LASTEXITCODE -ne 0) {
        throw "Gradle assembleRelease failed"
    }
}
finally {
    Pop-Location
    [Environment]::SetEnvironmentVariable('JAVA_TOOL_OPTIONS', $javaOptsSaved, 'Process')
}

$tmpDir = Join-Path ([System.IO.Path]::GetTempPath()) ("mf-android-sign-" + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Force -Path $tmpDir | Out-Null

$distDir = Join-Path $repoRoot 'dist'
New-Item -ItemType Directory -Force -Path $distDir | Out-Null

try {
    $ksPath = Join-Path $tmpDir 'signing.p12'
    $ksPass = $env:SIGNING_PASSWORD
    $keyPass = $env:SIGNING_KEY_PASSWORD
    $keyAlias = $env:SIGNING_KEY_ALIAS

    if (-not [string]::IsNullOrWhiteSpace($env:SIGNING_KEYSTORE_BASE64)) {
        if ([string]::IsNullOrWhiteSpace($ksPass)) {
            throw "SIGNING_PASSWORD is required when SIGNING_KEYSTORE_BASE64 is set"
        }
        if ([string]::IsNullOrWhiteSpace($keyPass)) {
            $keyPass = $ksPass
        }
        if ([string]::IsNullOrWhiteSpace($keyAlias)) {
            $keyAlias = 'release'
        }
        [System.IO.File]::WriteAllBytes($ksPath, [Convert]::FromBase64String($env:SIGNING_KEYSTORE_BASE64.Trim()))
    }
    elseif ($AllowEphemeralKey -or $env:ALLOW_EPHEMERAL_KEY -eq '1') {
        Write-Warning "Using ephemeral debug/test keystore because SIGNING_KEYSTORE_BASE64 is unset"
        $ksPass = 'ephemeral_pass_30000'
        $keyPass = $ksPass
        $keyAlias = 'release'
        $keytool = Join-Path $env:JAVA_HOME 'bin\keytool.exe'
        if (-not (Test-Path $keytool)) {
            $keytool = 'keytool'
        }
        & $keytool -genkeypair -noprompt `
            -keystore $ksPath `
            -storetype PKCS12 `
            -storepass $ksPass `
            -keypass $keyPass `
            -alias $keyAlias `
            -keyalg RSA `
            -keysize 3072 `
            -validity 365 `
            -dname 'CN=MusicFox Dev,OU=Dev,O=MusicFox,L=Unknown,ST=Unknown,C=CN'
        if ($LASTEXITCODE -ne 0) {
            throw "keytool failed generating ephemeral keystore"
        }
    }
    else {
        throw "SIGNING_KEYSTORE_BASE64 is not set and -AllowEphemeralKey was not requested"
    }

    $env:MF_KS_PASS = $ksPass
    $env:MF_KEY_PASS = $keyPass

    $apkOutDir = Join-Path $repoRoot 'android\app\build\outputs\apk\release'
    $variants = @('arm64-v8a', 'armeabi-v7a', 'x86', 'x86_64', 'universal')
    foreach ($variant in $variants) {
        $unsignedApk = Join-Path $apkOutDir "app-$variant-release-unsigned.apk"
        if (-not (Test-Path $unsignedApk)) {
            throw "Missing unsigned APK: $unsignedApk"
        }
        $alignedApk = Join-Path $tmpDir "app-$variant-aligned.apk"
        $finalApk = Join-Path $distDir "MusicFox-$Version-android-$variant.apk"
        Remove-Item -LiteralPath $finalApk -Force -ErrorAction SilentlyContinue
        Remove-Item -LiteralPath "$finalApk.idsig" -Force -ErrorAction SilentlyContinue

        & $zipalign -f -P 16 4 $unsignedApk $alignedApk
        if ($LASTEXITCODE -ne 0) { throw "zipalign failed for $variant" }
        & $zipalign -c -P 16 4 $alignedApk
        if ($LASTEXITCODE -ne 0) { throw "zipalign verify -P 16 failed for $variant" }

        & $apksigner sign `
            --ks $ksPath `
            --ks-pass env:MF_KS_PASS `
            --ks-key-alias $keyAlias `
            --key-pass env:MF_KEY_PASS `
            --v2-signing-enabled true `
            --v3-signing-enabled true `
            --out $finalApk `
            $alignedApk
        if ($LASTEXITCODE -ne 0) { throw "apksigner sign failed for $variant" }

        & $apksigner verify --verbose $finalApk
        if ($LASTEXITCODE -ne 0) { throw "apksigner verify failed for $variant" }
        Remove-Item -LiteralPath "$finalApk.idsig" -Force -ErrorAction SilentlyContinue
    }

    foreach ($variant in $variants) {
        $apkFile = Join-Path $distDir "MusicFox-$Version-android-$variant.apk"
        $badgingDump = (& $aapt2 dump badging $apkFile) -join "`n"
        if ($LASTEXITCODE -ne 0) { throw "aapt2 dump badging failed for $variant" }
        if ($badgingDump -notmatch "package:\s+name='com\.scluzlep\.musicfox'") {
            throw "aapt2 dump badging missing strict package name='com.scluzlep.musicfox' in $variant"
        }
        if ($badgingDump -notmatch [regex]::Escape("versionName='$verNoV'")) {
            throw "aapt2 dump badging missing versionName='$verNoV' in $variant"
        }
    }
    $arm64Apk = Join-Path $distDir "MusicFox-$Version-android-arm64-v8a.apk"

    $manifestDump = (& $aapt2 dump xmltree $arm64Apk --file AndroidManifest.xml) -join "`n"
    if ($LASTEXITCODE -ne 0) { throw "aapt2 dump xmltree failed" }
    if ($manifestDump -notmatch 'androidx\.core\.content\.FileProvider') {
        throw "FileProvider missing from AndroidManifest.xml"
    }
    if ($manifestDump -notmatch 'androidx\.core\.content\.FileProvider[\s\S]*?exported\(0x01010010\)=(false|\(type\s+0x12\)0x0)[\s\S]*?com\.scluzlep\.musicfox\.fileprovider') {
        throw "FileProvider android:exported=false / authority check failed"
    }

    Write-Host "==> Verified FileProvider (exported=false) and 16KB aligned signed APKs:"
    Get-ChildItem (Join-Path $distDir "MusicFox-$Version-android-*.apk") | Select-Object Name, Length
}
finally {
    [Environment]::SetEnvironmentVariable('MF_KS_PASS', $null, 'Process')
    [Environment]::SetEnvironmentVariable('MF_KEY_PASS', $null, 'Process')
    Remove-Item -LiteralPath $tmpDir -Recurse -Force -ErrorAction SilentlyContinue
}
