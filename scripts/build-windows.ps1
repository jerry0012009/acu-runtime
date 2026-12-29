param([string]$GoExecutable = 'go')
$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot -Parent
Push-Location $root
try {
    $architecture = (& $GoExecutable env GOARCH).Trim()
    if ($LASTEXITCODE -ne 0 -or $architecture -notin @('amd64', 'arm64')) { throw 'Unsupported Windows architecture' }
    $output = Join-Path $root "dist/windows-$architecture"
    $kernelDirectory = Join-Path $output 'kernel'
    New-Item -ItemType Directory -Force -Path $kernelDirectory | Out-Null
    $application = Join-Path $output 'ACU Runtime.exe'
    & $GoExecutable build -tags desktop,production -ldflags "-H windowsgui" -o $application .
    if ($LASTEXITCODE -ne 0) { throw 'Desktop build failed' }
    $release = (& $application --kernel-release-json | Out-String | ConvertFrom-Json)
    if ($release.sha256 -notmatch '^[0-9a-f]{64}$' -or $release.name -ne "magpie-cli-windows-$architecture.exe" -or $release.version -notmatch '^v\d+\.\d+\.\d+$') { throw 'Invalid kernel manifest' }
    $agents = (& $application --agent-packages-json | Out-String | ConvertFrom-Json)
    foreach ($name in @($agents.workbuddy.Name, $agents.chatgpt.Name)) {
        if ($name -and $name -notmatch '^[a-zA-Z0-9._-]+$') { throw 'Invalid agent package name' }
    }
    $appSHA256 = (Get-FileHash -LiteralPath $application -Algorithm SHA256).Hash.ToLowerInvariant()
    $kernel = Join-Path $kernelDirectory 'acu-kernel.exe'
    if (!(Test-Path -LiteralPath $kernel) -or (Get-FileHash -LiteralPath $kernel -Algorithm SHA256).Hash.ToLowerInvariant() -ne $release.sha256) {
        python scripts/download-release.py yetone/magpie $release.version $release.name $release.sha256 $kernel
        if ($LASTEXITCODE -ne 0) { throw 'Kernel download or checksum failed' }
    }
    $piDirectory = Join-Path $output 'pi-desktop'
    New-Item -ItemType Directory -Force -Path $piDirectory | Out-Null
    $piName = 'PI-Desktop-Portable-0.25.2.zip'
    $piSHA256 = '19d4d1a3d84a4b9d01a58c20ce2711f5edbca1366c2788fd847e628d8e44de85'
    $piArchive = Join-Path $piDirectory $piName
    if (!(Test-Path -LiteralPath $piArchive) -or (Get-FileHash -LiteralPath $piArchive -Algorithm SHA256).Hash.ToLowerInvariant() -ne $piSHA256) {
        python scripts/download-release.py vastsa/PI-Desktop v0.25.2 $piName $piSHA256 $piArchive
        if ($LASTEXITCODE -ne 0) { throw 'PI-Desktop download or checksum failed' }
    }
    $payload = Join-Path $root 'cmd/setup/payload.zip'
    Compress-Archive -LiteralPath $application, $kernelDirectory, $piDirectory, (Join-Path $root 'web/THIRD-PARTY-NOTICES.txt') -DestinationPath $payload -Force
    $installer = Join-Path $output 'ACU Runtime Setup.exe'
    $setupLinker = "-H windowsgui -X main.setupKernelVersion=$($release.version) -X main.setupKernelName=$($release.name) -X main.setupKernelSHA256=$($release.sha256) -X main.setupAppSHA256=$appSHA256 -X main.setupPiPackage=$piName -X main.setupPiSHA256=$piSHA256 -X main.setupWorkBuddyPackage=$($agents.workbuddy.Name) -X main.setupChatGPTPackage=$($agents.chatgpt.Name)"
    & $GoExecutable build -tags setup -ldflags $setupLinker -o $installer ./cmd/setup
    if ($LASTEXITCODE -ne 0) { throw 'Installer build failed' }
    $verifyOutput = Join-Path $output 'installer-verify.stdout.log'
    $verifyError = Join-Path $output 'installer-verify.stderr.log'
    $verification = Start-Process -FilePath $installer -ArgumentList '--verify-only' -WindowStyle Hidden -Wait -PassThru -RedirectStandardOutput $verifyOutput -RedirectStandardError $verifyError
    if (Test-Path -LiteralPath $verifyOutput) { Get-Content -LiteralPath $verifyOutput -Encoding utf8 }
    if ($verification.ExitCode -ne 0) {
        $detail = Get-Content -LiteralPath $verifyError -Encoding utf8 -Raw
        throw "Embedded installer payload validation failed: $detail"
    }
    Write-Output "Installer: $installer"
} finally {
    Pop-Location
}
