param([Parameter(Mandatory=$true)][string]$Installer, [string]$PreviousInstaller, [string]$PreviousVersion = '0.1.70', [string]$Version, [string]$ScreenshotPath, [switch]$LegacyInstaller, [switch]$ExerciseLocks, [switch]$CheckProgress)
$ErrorActionPreference = 'Stop'
$target = Join-Path $env:LOCALAPPDATA 'Programs/ACU Runtime'
if (Test-Path -LiteralPath $target) { throw 'Clean runner required: Runtime already exists' }
$installerPath = (Resolve-Path -LiteralPath $Installer).Path
$installerError = [IO.Path]::GetTempFileName()
$launchArgs = @{}
if (!$LegacyInstaller -and !$CheckProgress) { $launchArgs.ArgumentList = @('--no-dialog') }
if ($CheckProgress -and $ScreenshotPath) {
    Add-Type -AssemblyName System.Drawing
    Add-Type @'
using System;
using System.Runtime.InteropServices;
public static class SetupCapture {
    [DllImport("user32")] public static extern bool GetWindowRect(IntPtr window, out System.Drawing.Rectangle bounds);
    [DllImport("user32")] public static extern bool GetClientRect(IntPtr window, out System.Drawing.Rectangle bounds);
    [DllImport("user32")] public static extern bool PrintWindow(IntPtr window, IntPtr dc, uint flags);
    [DllImport("user32")] public static extern bool IsWindowVisible(IntPtr window);
    [DllImport("user32")] public static extern IntPtr SetThreadDpiAwarenessContext(IntPtr context);
}
'@ -ReferencedAssemblies System.Drawing.Primitives
    [SetupCapture]::SetThreadDpiAwarenessContext(-4) | Out-Null
}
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
function Start-UpgradeHandoff($OldRuntime) {
    $html = (Invoke-WebRequest -Uri $OldRuntime.origin -TimeoutSec 5).Content
    $token = [regex]::Match($html, 'name="acu-token" content="([^"]+)"').Groups[1].Value
    if (!$token) { throw 'Previous desktop did not serve session UI' }
    $arguments = @('--wait-pid', $OldRuntime.process.Id, '--target', ('"' + $target + '"'))
    if (!$CheckProgress) { $arguments += '--no-dialog' }
    $installer = Start-Process -FilePath $installerPath -ArgumentList $arguments -PassThru -RedirectStandardError $installerError
    Invoke-RestMethod -Uri ($OldRuntime.origin + '/runtime/desktop/quit') -Method Post -Headers @{'X-ACU-Token'=$token;Origin=$OldRuntime.origin} -ContentType 'application/json' -Body '{}' -TimeoutSec 5 | Out-Null
    return $installer
}
function Assert-UserFiles {
    foreach ($file in $configHashes.Keys) {
        if ((Get-FileHash -LiteralPath $file -Algorithm SHA256).Hash -ne $configHashes[$file]) { throw 'Runtime upgrade changed an existing Codex configuration or identity' }
    }
    if ($ExerciseLocks -and !$configHashes.ContainsKey($authFile) -and (Test-Path -LiteralPath $authFile)) { throw 'Upgrade created an identity file' }
}
function Test-LockedUpgrade($OldRuntime) {
    $appFile = Join-Path $target 'ACU Runtime.exe'
    $payload = Split-Path -Parent $installerPath
    $nextApp = (Get-FileHash -LiteralPath (Join-Path $payload 'ACU Runtime.exe')).Hash
    $nextKernel = (Get-FileHash -LiteralPath (Join-Path $payload 'kernel/acu-kernel.exe')).Hash
    $original = @{}
    foreach ($file in @($appFile, $image, (Join-Path $target 'THIRD-PARTY-NOTICES.txt'))) {
        $original[$file] = (Get-FileHash -LiteralPath $file).Hash
    }
    if ($original[$appFile] -eq $nextApp -or $original[$image] -eq $nextKernel) { throw 'Cross-version rollback requires two distinct executable pairs' }
    $lock = [IO.File]::Open($image, 'Open', 'Read', 'ReadWrite')
    try {
        $failed = Start-UpgradeHandoff $OldRuntime
        $sawNewApp = $false
        $deadline = (Get-Date).AddSeconds(65)
        while (!$failed.WaitForExit(250)) {
            if ((Get-Date) -gt $deadline) { throw 'Locked cross-version upgrade timed out' }
            # Stop opening the file once observed, leaving rollback unobstructed.
            if (!$sawNewApp -and (Get-FileHash -LiteralPath $appFile).Hash -eq $nextApp) { $sawNewApp = $true }
        }
        $diagnostic = Get-Content -LiteralPath $installerError -Encoding utf8 -Raw
        if (!$sawNewApp) { throw 'Failed to observe the new Runtime before rollback' }
        if ($failed.ExitCode -ne 1 -or $diagnostic -notmatch 'acu-kernel\.exe' -or $diagnostic -notmatch 'Windows 错误 (5|32)）' -or $diagnostic -match '无法完整恢复') {
            throw 'Expected a locked-kernel failure with successful rollback'
        }
        if (!$OldRuntime.process.HasExited -or $unrelated.HasExited) { throw 'Unexpected process state after failed handoff' }
        foreach ($file in $original.Keys) {
            if ((Get-FileHash -LiteralPath $file).Hash -ne $original[$file]) { throw "Rollback failed for $(Split-Path -Leaf $file)" }
        }
        Assert-UserFiles
        Write-Host 'Cross-version lock: observed candidate Runtime, kernel replacement failed, original Runtime, kernel, notices and user files restored'
    } finally { $lock.Dispose() }
    $restarted = Start-Process -FilePath $appFile -WorkingDirectory $target -PassThru
    $ready = Wait-InstalledRuntime $PreviousVersion
    $serving = Invoke-RestMethod 'http://127.0.0.1:3425/' -TimeoutSec 5
    if ($ready.process.Id -ne $restarted.Id -or $serving.version -ne '0.1.6343' -or $unrelated.HasExited) { throw 'Previous installation failed to recover' }
    Assert-UserFiles
    Write-Host "Restarted restored $PreviousVersion with kernel $($serving.version), ready=true, independent MCP alive"
    return $ready
}
try {
$started = [Diagnostics.Stopwatch]::StartNew()
if ($PreviousInstaller) {
    $previous = Start-Process -FilePath (Resolve-Path -LiteralPath $PreviousInstaller).Path -ArgumentList @('--target', ('"' + $target + '"'), '--no-dialog') -WindowStyle Hidden -PassThru -RedirectStandardError $installerError
    if (!$previous.WaitForExit(180000)) {
        $previous.Kill()
        throw "Previous Runtime $PreviousVersion Setup timed out after 180 seconds"
    }
    if ($previous.ExitCode -ne 0) {
        $diagnostic = Get-Content -LiteralPath $installerError -Encoding utf8 -Raw
        throw "Previous Runtime $PreviousVersion Setup failed (exit $($previous.ExitCode)): $diagnostic"
    }
    Write-Output ('Previous Runtime {0} installed in {1:N1} seconds' -f $PreviousVersion, $started.Elapsed.TotalSeconds)
    $old = Wait-InstalledRuntime $PreviousVersion
    if ($ExerciseLocks) {
        $image = Join-Path $target 'kernel/acu-kernel.exe'
        $other = Join-Path $env:RUNNER_TEMP 'acu-kernel.exe'
        Copy-Item -LiteralPath $image -Destination $other
        $unrelated = Start-ImageHelper $other
        if ((Invoke-RestMethod 'http://127.0.0.1:3425/').version -ne '0.1.6343') { throw 'Unexpected previous kernel' }
    }
    $codexConfig = Join-Path $env:USERPROFILE '.codex/config.toml'
    if (!(Test-Path -LiteralPath $codexConfig)) {
        New-Item -ItemType Directory -Force (Split-Path $codexConfig -Parent) | Out-Null
        '[mcp_servers.upgrade_preservation_fixture]`ncommand = "preserved-by-runtime-upgrade"' -replace '`n', "`n" | Set-Content -LiteralPath $codexConfig -Encoding utf8NoBOM
    }
    $authFile = Join-Path $env:USERPROFILE '.codex/auth.json'
    foreach ($file in @($codexConfig, $authFile)) {
        if (Test-Path -LiteralPath $file) { $configHashes[$file] = (Get-FileHash -LiteralPath $file -Algorithm SHA256).Hash }
    }
    if ($ExerciseLocks) {
        $old = Test-LockedUpgrade $old
        $helpers = @(1..3 | ForEach-Object { Start-ImageHelper $image })
        Start-Sleep -Seconds 2
        if ($unrelated.HasExited -or @($helpers | Where-Object HasExited).Count) { throw 'Expected four live stdio helpers' }
        Write-Output 'Previous desktop ready with three bundled MCPs and one independent MCP'
    }
    # Exercise the same exact-process handoff used by the in-app updater.
    $started.Restart()
    $setup = Start-UpgradeHandoff $old
} else {
    # No --target: exercise the same installation and shortcut path as double-click.
    if (!$CheckProgress) { $launchArgs.WindowStyle = 'Hidden' }
    $setup = Start-Process -FilePath $installerPath @launchArgs -PassThru -RedirectStandardError $installerError
}
$expected = $Version
if (!$expected) { $expected = [regex]::Match((Get-Content update.go -Raw), 'const appVersion = "([^"]+)"').Groups[1].Value }
$origin = $null
    if ($CheckProgress) {
        do {
            $setup.Refresh()
            if ($setup.MainWindowTitle -like 'ACU Runtime *') { break }
            Start-Sleep -Milliseconds 100
        } until ($setup.HasExited -or $started.Elapsed.TotalSeconds -gt 90)
        if ($setup.MainWindowTitle -notlike 'ACU Runtime *') { throw 'Native Setup progress window was not shown' }
        if ($ScreenshotPath) {
            $handle = $setup.MainWindowHandle
            $bounds = $client = [Drawing.Rectangle]::Empty
            if (![SetupCapture]::GetWindowRect($handle, [ref]$bounds) -or ![SetupCapture]::GetClientRect($handle, [ref]$client)) { throw 'Missing Setup bounds' }
            $width = $bounds.Width - $bounds.X
            $height = $bounds.Height - $bounds.Y
            $border = ($width - $client.Width) / 2
            $barY = [int]($height - $border - $client.Height * 63 / 128)
            $bitmap = [Drawing.Bitmap]::new($width, $height)
            $graphics = [Drawing.Graphics]::FromImage($bitmap)
            $deadline = (Get-Date).AddSeconds(30)
            try {
                do {
                    $dc = $graphics.GetHdc()
                    try { $printed = [SetupCapture]::PrintWindow($handle, $dc, 2) } finally { $graphics.ReleaseHdc($dc) }
                    $fill = $bitmap.GetPixel([int]($border + $client.Width * 0.18), $barY)
                    $track = $bitmap.GetPixel([int]($border + $client.Width * 0.79), $barY)
                    if ($printed -and ($fill.R - $fill.B) -gt 70 -and $fill -ne $track -and [SetupCapture]::IsWindowVisible($handle)) {
                        $bitmap.Save($ScreenshotPath, [Drawing.Imaging.ImageFormat]::Png)
                        break
                    }
                    Start-Sleep -Milliseconds 60
                } until ($setup.HasExited -or (Get-Date) -gt $deadline)
                if (!(Test-Path $ScreenshotPath)) {
                    $bitmap.Save($ScreenshotPath, [Drawing.Imaging.ImageFormat]::Png)
                    throw 'No visible Setup extraction progress captured'
                }
            } finally { $graphics.Dispose(); $bitmap.Dispose() }
            Write-Output "Setup screenshot: $ScreenshotPath"
        }
        Write-Output 'Native Setup progress window visible'
    }
    if (!$setup.WaitForExit(90000)) {
        $setup.Kill()
        throw 'Runtime Setup did not exit within 90 seconds'
    }
    $diagnostic = Get-Content -LiteralPath $installerError -Encoding utf8 -Raw
    if ($setup.ExitCode -ne 0) { throw "Runtime Setup failed (exit $($setup.ExitCode)): $diagnostic" }
    if (!$PreviousInstaller -or !$ExerciseLocks) { Write-Output ('Setup completed in {0:N1} seconds' -f $started.Elapsed.TotalSeconds) }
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
    Assert-UserFiles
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
