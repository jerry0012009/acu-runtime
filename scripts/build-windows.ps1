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
    $office = Join-Path $output 'office'
    New-Item -ItemType Directory -Force -Path $office | Out-Null
    Copy-Item -LiteralPath (Join-Path $root 'office/package.json'), (Join-Path $root 'office/package-lock.json') -Destination $office
    Push-Location $office
    try {
        Remove-Item Env:GH_TOKEN, Env:GITHUB_TOKEN -ErrorAction SilentlyContinue
        & npm ci --ignore-scripts --no-audit --no-fund
        if ($LASTEXITCODE -ne 0) { throw 'Office dependency installation failed' }
        & node (Join-Path $root 'office/stage.mjs') win32 x64
        if ($LASTEXITCODE -ne 0) { throw 'Office runtime staging failed' }
    } finally { Pop-Location }
    foreach ($required in @('paseo.mjs', 'bin/node.exe', 'bin/codex.exe', 'node_modules/@getpaseo/server/dist/server/web-ui/index.html')) {
        if (!(Test-Path -LiteralPath (Join-Path $office $required) -PathType Leaf)) { throw "Missing staged Office file: $required" }
    }
    $claude = Get-ChildItem -LiteralPath (Join-Path $office 'node_modules/@anthropic-ai') -Filter 'claude.exe' -File -Recurse | Select-Object -First 1
    if (!$claude) { throw 'Missing staged Claude Code executable' }
    $payload = Join-Path $root 'cmd/setup/payload.zip'
    Compress-Archive -LiteralPath $application, $kernelDirectory, $office, (Join-Path $root 'web/THIRD-PARTY-NOTICES.txt') -DestinationPath $payload -Force
    $installer = Join-Path $output 'ACU Runtime Setup.exe'
    $setupLinker = "-H windowsgui -X main.setupKernelVersion=$($release.version) -X main.setupKernelName=$($release.name) -X main.setupKernelSHA256=$($release.sha256) -X main.setupAppSHA256=$appSHA256 -X main.setupWorkBuddyPackage=$($agents.workbuddy.Name) -X main.setupChatGPTPackage=$($agents.chatgpt.Name)"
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
    if ((Get-Item -LiteralPath $installer).Length -ge 512MB) { throw 'Installer exceeds the 512 MiB update limit' }
    Write-Output "Installer: $installer"
} finally {
    Pop-Location
}
