param(
    [Parameter(Mandatory = $true)][string]$CodexVersion,
    [Parameter(Mandatory = $true)][string]$DeviceAuthVersion,
    [Parameter(Mandatory = $true)][string]$RuntimeVersion,
    [Parameter(Mandatory = $true)][string]$RuntimeRoot
)

$ErrorActionPreference = 'Stop'
$outputRoot = Join-Path $env:RUNNER_TEMP 'acu-codex-login-port'
New-Item -ItemType Directory -Force -Path $outputRoot | Out-Null
$script:evidence = [ordered]@{
    runtime = [ordered]@{}
    callback = [ordered]@{}
    deviceAuth = [ordered]@{}
    preflight = [ordered]@{}
    error = ''
}

function Save-Evidence {
    $script:evidence | ConvertTo-Json -Depth 12 | Set-Content -LiteralPath (Join-Path $outputRoot 'result.json') -Encoding utf8
}

function Get-ProcessSummary([int]$ProcessId) {
    try {
        $process = Get-Process -Id $ProcessId -ErrorAction Stop
        $path = ''
        try { $path = $process.Path } catch {}
        return [ordered]@{
            pid = $ProcessId
            name = $process.ProcessName
            path = if ($path) { [IO.Path]::GetFileName($path) } else { '' }
        }
    } catch {
        return [ordered]@{ pid = $ProcessId; name = ''; path = '' }
    }
}

function Get-LocalPortSnapshot([string]$Label) {
    $connections = @(Get-NetTCPConnection -LocalPort 1455,1457 -State Listen -ErrorAction SilentlyContinue)
    $ports = @(
        foreach ($connection in $connections) {
            [ordered]@{
                address = $connection.LocalAddress
                port = $connection.LocalPort
                owningPid = $connection.OwningProcess
                process = Get-ProcessSummary $connection.OwningProcess
            }
        }
    )
    return [ordered]@{ label = $Label; ports = $ports }
}

function Get-ProcessTree([int]$RootPid) {
    $all = @(Get-CimInstance Win32_Process -ErrorAction SilentlyContinue)
    $ids = [Collections.Generic.HashSet[int]]::new()
    $pending = [Collections.Generic.Queue[int]]::new()
    $pending.Enqueue($RootPid)
    while ($pending.Count -gt 0) {
        $current = $pending.Dequeue()
        if (!$ids.Add($current)) { continue }
        foreach ($child in $all | Where-Object { $_.ParentProcessId -eq $current }) {
            $pending.Enqueue([int]$child.ProcessId)
        }
    }
    return @($ids | Sort-Object)
}

function Get-TreeListeners([int]$RootPid) {
    $listeners = @()
    foreach ($processId in Get-ProcessTree $RootPid) {
        foreach ($connection in @(Get-NetTCPConnection -OwningProcess $processId -State Listen -ErrorAction SilentlyContinue)) {
            if ($connection.LocalAddress -ne '127.0.0.1' -and $connection.LocalAddress -ne '::1') { continue }
            $listeners += [ordered]@{
                address = $connection.LocalAddress
                port = $connection.LocalPort
                owningPid = $processId
                process = Get-ProcessSummary $processId
            }
        }
    }
    return $listeners
}

function Get-PortConfiguration {
    $records = @()
    foreach ($base in @($env:APPDATA, $env:LOCALAPPDATA)) {
        if (!$base -or !(Test-Path -LiteralPath $base)) { continue }
        foreach ($name in @('settings.json', 'web-page.json')) {
            foreach ($file in @(Get-ChildItem -LiteralPath $base -Filter $name -File -Recurse -ErrorAction SilentlyContinue)) {
                try {
                    $value = Get-Content -LiteralPath $file.FullName -Raw -Encoding utf8 | ConvertFrom-Json
                    $records += [ordered]@{
                        file = $name
                        port = $value.port
                        gatewayPort = $value.gatewayPort
                        mode = $value.mode
                        address = $value.address
                    }
                } catch {}
            }
        }
    }
    return $records
}

function Resolve-CodexExecutable([string]$Root, [string]$Shim) {
    $native = @(Get-ChildItem -LiteralPath $Root -Filter 'codex.exe' -File -Recurse -ErrorAction SilentlyContinue |
        Where-Object { $_.FullName -match 'x86_64-pc-windows-msvc[\\/]bin[\\/]codex\.exe$' } |
        Select-Object -First 1)
    if ($native.Count -eq 1) { return $native[0].FullName }
    return $Shim
}

function Get-CodexVersion([string]$Executable, [string]$Version) {
    $output = ''
    $exitCode = $null
    try {
        $output = (& $Executable --version 2>&1 | Out-String).Trim()
        $exitCode = $LASTEXITCODE
    } catch {}
    return [ordered]@{
        requested = $Version
        path = $Executable
        exists = Test-Path -LiteralPath $Executable
        commandExitCode = $exitCode
        reportedVersion = if ($output -match '(?m)^codex-cli\s+([^\s]+)') { $matches[1] } else { '' }
    }
}

function Invoke-CodexLoginProbe([string]$Label, [string]$Executable, [int]$Seconds = 8) {
    $codexHome = Join-Path $outputRoot "codex-home-$Label"
    New-Item -ItemType Directory -Force -Path $codexHome | Out-Null
    $stdout = Join-Path $outputRoot "$Label.stdout"
    $stderr = Join-Path $outputRoot "$Label.stderr"
    $before = Get-LocalPortSnapshot "$Label-before"
    $process = Start-Process -FilePath $Executable -ArgumentList @('login') -WorkingDirectory $codexHome -WindowStyle Hidden -PassThru -RedirectStandardOutput $stdout -RedirectStandardError $stderr -Environment @{ CODEX_HOME = $codexHome }
    Start-Sleep -Seconds $Seconds
    $during = Get-LocalPortSnapshot "$Label-during"
    $treeListeners = @(Get-TreeListeners $process.Id)
    $exited = $process.HasExited
    $exitCode = $null
    if ($exited) { $exitCode = $process.ExitCode }
    if (!$exited) {
        & taskkill.exe /PID $process.Id /T /F | Out-Null
        $process.WaitForExit()
        $exitCode = $process.ExitCode
    }
    $after = Get-LocalPortSnapshot "$Label-after"
    $text = ''
    try { $text = (Get-Content -LiteralPath $stderr -Raw -Encoding utf8) + (Get-Content -LiteralPath $stdout -Raw -Encoding utf8) } catch {}
    Remove-Item -LiteralPath $stdout, $stderr -Force -ErrorAction SilentlyContinue
    return [ordered]@{
        label = $Label
        executable = $Executable
        before = $before.ports
        during = $during.ports
        after = $after.ports
        processListeners = $treeListeners
        exitedBeforeCleanup = $exited
        exitCode = $exitCode
        reportedLoginServer = $text -match 'Starting local login server'
        reportedPermissionError = $text -match '10013|access permissions'
    }
}

function Invoke-DeviceAuthProbe([string]$Executable) {
    $codexHome = Join-Path $outputRoot 'codex-home-device-auth'
    New-Item -ItemType Directory -Force -Path $codexHome | Out-Null
    $stdout = Join-Path $outputRoot 'device-auth.stdout'
    $stderr = Join-Path $outputRoot 'device-auth.stderr'
    $process = Start-Process -FilePath $Executable -ArgumentList @('login', '--device-auth') -WorkingDirectory $codexHome -WindowStyle Hidden -PassThru -RedirectStandardOutput $stdout -RedirectStandardError $stderr -Environment @{ CODEX_HOME = $codexHome }
    Start-Sleep -Seconds 20
    $exited = $process.HasExited
    $exitCode = $null
    if ($exited) { $exitCode = $process.ExitCode }
    if (!$exited) {
        & taskkill.exe /PID $process.Id /T /F | Out-Null
        $process.WaitForExit()
        $exitCode = $process.ExitCode
    }
    $text = ''
    try { $text = (Get-Content -LiteralPath $stderr -Raw -Encoding utf8) + (Get-Content -LiteralPath $stdout -Raw -Encoding utf8) } catch {}
    Remove-Item -LiteralPath $stdout, $stderr -Force -ErrorAction SilentlyContinue
    return [ordered]@{
        version = $DeviceAuthVersion
        executable = $Executable
        exitCode = $exitCode
        exitedBeforeCleanup = $exited
        printedDevicePrompt = $text -match 'device code authorization|deviceauth'
        reportedUnsupported = $text -match 'not enabled|not found|unsupported'
    }
}

$runtime = $null
try {
    $codexRoot = Join-Path $outputRoot "codex-$CodexVersion"
    $deviceRoot = Join-Path $outputRoot "codex-$DeviceAuthVersion"
    npm install --silent --no-save --prefix $codexRoot "@openai/codex@$CodexVersion"
    npm install --silent --no-save --prefix $deviceRoot "@openai/codex@$DeviceAuthVersion"
    $codexShim = Join-Path $codexRoot 'node_modules/.bin/codex.cmd'
    $deviceShim = Join-Path $deviceRoot 'node_modules/.bin/codex.cmd'
    if (!(Test-Path -LiteralPath $codexShim) -or !(Test-Path -LiteralPath $deviceShim)) {
        throw 'Official Codex CLI installation did not produce both command shims'
    }
    $codexExecutable = Resolve-CodexExecutable $codexRoot $codexShim
    $deviceExecutable = Resolve-CodexExecutable $deviceRoot $deviceShim
    $script:evidence.preflight = [ordered]@{
        codex = Get-CodexVersion $codexExecutable $CodexVersion
        deviceAuth = Get-CodexVersion $deviceExecutable $DeviceAuthVersion
    }
    Save-Evidence

    $runtimeExe = Join-Path $RuntimeRoot 'ACU Runtime.exe'
    $runtime = Start-Process -FilePath $runtimeExe -WorkingDirectory $RuntimeRoot -WindowStyle Hidden -PassThru
    $runtimeOrigin = $null
    $runtimeStatus = $null
    $deadline = (Get-Date).AddSeconds(90)
    do {
        foreach ($connection in @(Get-NetTCPConnection -OwningProcess $runtime.Id -State Listen -ErrorAction SilentlyContinue)) {
            if ($connection.LocalAddress -ne '127.0.0.1') { continue }
            try {
                $candidate = "http://127.0.0.1:$($connection.LocalPort)"
                $status = Invoke-RestMethod -Uri "$candidate/runtime/status" -TimeoutSec 3
                if ($status.version -eq $RuntimeVersion -and $status.ready) {
                    $runtimeOrigin = $candidate
                    $runtimeStatus = $status
                    break
                }
            } catch {}
        }
        if (!$runtimeOrigin) { Start-Sleep -Milliseconds 500 }
    } until ($runtimeOrigin -or (Get-Date) -gt $deadline)
    if (!$runtimeOrigin) { throw 'Published Runtime did not reach ready state' }

    $runtimeListeners = @(Get-TreeListeners $runtime.Id)
    $codexStatus = @($runtimeStatus.agents | Where-Object { $_.id -eq 'codex' } | ForEach-Object {
        [ordered]@{
            detected = $_.detected
            connected = $_.connected
            configFound = $_.configFound
            canConnect = $_.canConnect
        }
    })
    $runningState = Get-LocalPortSnapshot 'runtime-running-before-codex'
    $runningProbe = Invoke-CodexLoginProbe 'runtime-running-codex-off' $codexExecutable
    $runningStateAfter = Get-LocalPortSnapshot 'runtime-running-after-codex'
    $runningSettings = Get-PortConfiguration
    $script:evidence.runtime = [ordered]@{
        version = $runtimeStatus.version
        desktop = $runtimeStatus.desktop
        ready = $runtimeStatus.ready
        kernelFound = $runtimeStatus.kernelFound
        codex = $codexStatus
        runtimeListeners = $runtimeListeners
        settingsPortFields = $runningSettings
    }
    $script:evidence.callback = [ordered]@{
        preferredPort = 1455
        fallbackPort = 1457
        running = [ordered]@{
            before = $runningState.ports
            probe = $runningProbe
            after = $runningStateAfter.ports
        }
    }
    Save-Evidence

    & taskkill.exe /PID $runtime.Id /T /F | Out-Null
    $runtime = $null
    Start-Sleep -Seconds 3
    $stoppedState = Get-LocalPortSnapshot 'runtime-stopped'
    $stoppedProbe = Invoke-CodexLoginProbe 'runtime-stopped-codex-off' $codexExecutable
    $deviceProbe = Invoke-DeviceAuthProbe $deviceExecutable
    $excluded = @(netsh.exe interface ipv4 show excludedportrange protocol=tcp 2>&1 | Out-String)
    $script:evidence.callback.stopped = [ordered]@{
        before = $stoppedState.ports
        probe = $stoppedProbe
    }
    $script:evidence.deviceAuth = $deviceProbe
    $script:evidence.excludedPortRange = $excluded
    Save-Evidence
} catch {
    $script:evidence.error = $_.Exception.Message
    Save-Evidence
    throw
} finally {
    if ($runtime -and !$runtime.HasExited) {
        & taskkill.exe /PID $runtime.Id /T /F | Out-Null
    }
    Save-Evidence
}
Get-Content -LiteralPath (Join-Path $outputRoot 'result.json') -Raw
