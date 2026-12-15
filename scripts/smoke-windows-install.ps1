param([Parameter(Mandatory=$true)][string]$Installer, [string]$PreviousInstaller, [string]$PreviousVersion = '0.1.70', [string]$Version, [switch]$LegacyInstaller, [switch]$ExerciseLocks)
$ErrorActionPreference = 'Stop'
$target = Join-Path $env:LOCALAPPDATA 'Programs/ACU Runtime'
if (Test-Path -LiteralPath $target) { throw 'Clean runner required: Runtime already exists' }
$installerPath = (Resolve-Path -LiteralPath $Installer).Path
$installerError = [IO.Path]::GetTempFileName()
$launchArgs = @{}
if (!$LegacyInstaller) { $launchArgs.ArgumentList = @('--no-dialog') }
function Wait-InstalledRuntime([string]$Version) {
    $deadline = (Get-Date).AddSeconds(90)
    do {
        foreach ($app in @(Get-Process -Name 'ACU Runtime' -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq (Join-Path $target 'ACU Runtime.exe') })) {
            foreach ($connection in @(Get-NetTCPConnection -OwningProcess $app.Id -State Listen -ErrorAction SilentlyContinue | Where-Object LocalAddress -eq '127.0.0.1')) {
                try {
                    $candidate = 'http://127.0.0.1:' + $connection.LocalPort
                    $status = Invoke-RestMethod -Uri ($candidate + '/runtime/status') -TimeoutSec 3
                    if ($status.version -eq $Version -and $status.desktop -and $status.ready) { return @{origin=$candidate; process=$app} }
                } catch {}
            }
        }
        Start-Sleep -Milliseconds 500
    } until ((Get-Date) -gt $deadline)
    throw "Installed Runtime $Version failed to reach ready state"
}
$configHashes = @{}
function Start-ImageHelper([string]$Path) {
    $start = [Diagnostics.ProcessStartInfo]::new($Path, 'mcp image')
    $start.UseShellExecute = $false
    $start.CreateNoWindow = $true
    $start.RedirectStandardInput = $true
    $start.RedirectStandardOutput = $true
    $start.RedirectStandardError = $true
    return [Diagnostics.Process]::Start($start)
}
if ($PreviousInstaller) {
    $previous = Start-Process -FilePath (Resolve-Path -LiteralPath $PreviousInstaller).Path -ArgumentList @('--target', ('"' + $target + '"')) -WindowStyle Hidden -PassThru
    if (!$previous.WaitForExit(60000) -or $previous.ExitCode -ne 0) { throw 'Previous release installation failed' }
    $old = Wait-InstalledRuntime $PreviousVersion
    if ($ExerciseLocks) {
        $image = Join-Path $target 'kernel/acu-kernel.exe'
        $other = Join-Path $env:RUNNER_TEMP 'acu-kernel.exe'
        Copy-Item -LiteralPath $image -Destination $other
        $unrelated = Start-ImageHelper $other
        $helpers = @(1..3 | ForEach-Object { Start-ImageHelper $image })
        Start-Sleep -Seconds 2
        if ($unrelated.HasExited -or @($helpers | Where-Object HasExited).Count) { throw 'Expected four live stdio helpers' }
        if ((Invoke-RestMethod 'http://127.0.0.1:3425/').version -ne '0.1.6343') { throw 'Unexpected previous kernel' }
        Write-Output 'Previous desktop ready with three bundled MCPs and one independent MCP'
    }
    $codexConfig = Join-Path $env:USERPROFILE '.codex/config.toml'
    if (!(Test-Path -LiteralPath $codexConfig)) {
        New-Item -ItemType Directory -Force (Split-Path $codexConfig -Parent) | Out-Null
        '[mcp_servers.upgrade_preservation_fixture]`ncommand = "preserved-by-runtime-upgrade"' -replace '`n', "`n" | Set-Content -LiteralPath $codexConfig -Encoding utf8NoBOM
    }
    foreach ($file in @((Join-Path $env:USERPROFILE '.codex/config.toml'), (Join-Path $env:USERPROFILE '.codex/auth.json'))) {
        if (Test-Path -LiteralPath $file) { $configHashes[$file] = (Get-FileHash -LiteralPath $file -Algorithm SHA256).Hash }
    }
    $html = (Invoke-WebRequest -Uri $old.origin -TimeoutSec 5).Content
    $token = [regex]::Match($html, 'name="acu-token" content="([^"]+)"').Groups[1].Value
    # Exercise the same exact-process handoff used by the in-app updater.
    $launchArgs.ArgumentList = @($launchArgs.ArgumentList) + @('--wait-pid', $old.process.Id, '--target', ('"' + $target + '"'))
    $setup = Start-Process -FilePath $installerPath @launchArgs -WindowStyle Hidden -PassThru -RedirectStandardError $installerError
    Invoke-RestMethod -Uri ($old.origin + '/runtime/desktop/quit') -Method Post -Headers @{'X-ACU-Token'=$token;Origin=$old.origin} -ContentType 'application/json' -Body '{}' -TimeoutSec 5 | Out-Null
} else {
    # No --target: exercise the same installation and shortcut path as double-click.
    $setup = Start-Process -FilePath $installerPath @launchArgs -WindowStyle Hidden -PassThru -RedirectStandardError $installerError
}
$expected = $Version
if (!$expected) { $expected = [regex]::Match((Get-Content update.go -Raw), 'const appVersion = "([^"]+)"').Groups[1].Value }
$origin = $null
try {
    if (!$setup.WaitForExit(90000)) {
        $setup.Kill()
        throw 'Runtime Setup did not exit within 90 seconds'
    }
    $diagnostic = Get-Content -LiteralPath $installerError -Encoding utf8 -Raw
    if ($setup.ExitCode -ne 0) { throw "Runtime Setup failed (exit $($setup.ExitCode)): $diagnostic" }
    if ($ExerciseLocks) {
        if ($unrelated.HasExited -or @($helpers | Where-Object { !$_.HasExited }).Count) { throw 'Wrong process set stopped during update' }
        Write-Output 'Three confirmed blockers exited and the independent MCP survived'
    }
    if (!$PreviousInstaller) {
        $shortcut = Join-Path ([Environment]::GetFolderPath('Programs')) 'ACU Runtime.lnk'
        if (!(Test-Path -LiteralPath $shortcut -PathType Leaf)) { throw "Start menu shortcut was not created: $diagnostic" }
        $shell = New-Object -ComObject WScript.Shell
        if ($shell.CreateShortcut($shortcut).TargetPath -ne (Join-Path $target 'ACU Runtime.exe')) { throw 'Start menu shortcut points to the wrong target' }
    }
    $deadline = (Get-Date).AddSeconds(90)
    do {
        $apps = @(Get-Process -Name 'ACU Runtime' -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq (Join-Path $target 'ACU Runtime.exe') })
        foreach ($app in $apps) {
            foreach ($connection in @(Get-NetTCPConnection -OwningProcess $app.Id -State Listen -ErrorAction SilentlyContinue | Where-Object LocalAddress -eq '127.0.0.1')) {
                try {
                    $candidate = 'http://127.0.0.1:' + $connection.LocalPort
                    $status = Invoke-RestMethod -Uri ($candidate + '/runtime/status') -TimeoutSec 3
                    if ($status.version -eq $expected -and $status.desktop -and $status.ready) { $origin = $candidate; break }
                } catch {}
            }
            if ($origin) { break }
        }
        if (!$origin) { Start-Sleep -Milliseconds 500 }
    } until ($origin -or (Get-Date) -gt $deadline)
    if (!$origin) { throw 'Installed native Runtime failed to reach ready state' }
    foreach ($file in $configHashes.Keys) {
        if ((Get-FileHash -LiteralPath $file -Algorithm SHA256).Hash -ne $configHashes[$file]) { throw 'Runtime upgrade changed an existing Codex configuration or identity' }
    }
    $kernel = Invoke-RestMethod 'http://127.0.0.1:3425/' -TimeoutSec 5
    $kernelExpected = [regex]::Match((Get-Content kernel_install.go -Raw), 'const kernelVersion = "v([^"]+)"').Groups[1].Value
    if ($LegacyInstaller -and $Version -eq '0.1.137') { $kernelExpected = '0.1.4667' }
    if ($kernel.version -ne $kernelExpected) { throw 'Updated Runtime is still serving the previous kernel' }
    $html = (Invoke-WebRequest -UseBasicParsing -Uri $origin -TimeoutSec 5).Content
    $token = [regex]::Match($html, 'name="acu-token" content="([^"]+)"').Groups[1].Value
    if (!$token) { throw 'Installed Runtime did not serve session UI' }
    Invoke-RestMethod -Uri ($origin + '/runtime/desktop/quit') -Method Post -Headers @{'X-ACU-Token'=$token} -ContentType 'application/json' -Body '{}' -TimeoutSec 5 | Out-Null
    if ($ExerciseLocks) {
        if (!$app.WaitForExit(15000)) { throw 'Updated desktop failed to quit' }
        $files = @((Join-Path $target 'ACU Runtime.exe'), $image, (Join-Path $target 'THIRD-PARTY-NOTICES.txt'))
        $before = @(Get-FileHash -LiteralPath $files | Select-Object -ExpandProperty Hash)
        $lock = [IO.File]::Open($image, 'Open', 'Read', 'ReadWrite')
        try {
            $failed = Start-Process -FilePath $installerPath -ArgumentList '--no-dialog' -WindowStyle Hidden -PassThru -RedirectStandardError $installerError
            if (!$failed.WaitForExit(60000) -or $failed.ExitCode -eq 0) { throw 'External file lock must fail Setup' }
            if ((Get-Content $installerError -Raw) -notmatch 'acu-kernel.exe') { throw 'Missing locked kernel diagnostic' }
            $after = @(Get-FileHash -LiteralPath $files | Select-Object -ExpandProperty Hash)
            if ((Compare-Object $before $after) -or $unrelated.HasExited) { throw 'Failed installation changed payload or stopped unrelated helper' }
            Write-Output 'External file lock returned nonzero with matching file hashes'
        } finally { $lock.Dispose() }
    }
    Write-Output "Clean native Runtime installation verified: $expected, ready=true"
} finally {
    if ($ExerciseLocks) {
        foreach ($child in @($helpers) + @($unrelated)) {
            if ($child -and !$child.HasExited) { $child.StandardInput.Close(); if (!$child.WaitForExit(3000)) { $child.Kill() } }
        }
    }
    # Only this disposable runner's freshly installed Runtime is stopped.
    Get-Process -Name 'ACU Runtime' -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq (Join-Path $target 'ACU Runtime.exe') } | Stop-Process -ErrorAction SilentlyContinue
    Remove-Item -LiteralPath $installerError -ErrorAction SilentlyContinue
}
