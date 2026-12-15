# Disposable GitHub-hosted desktop only. No account login or real inference.
$ErrorActionPreference = 'Stop'
if ($env:GITHUB_ACTIONS -ne 'true' -or $env:RUNNER_ENVIRONMENT -ne 'github-hosted' -or (Test-Path "$env:USERPROFILE/.codex/auth.json")) { throw 'Clean hosted runner required' }
Add-Type -AssemblyName UIAutomationClient
Add-Type -AssemblyName UIAutomationTypes
Add-Type -AssemblyName System.Windows.Forms
$package = Get-AppxPackage -Name OpenAI.Codex | Select-Object -First 1
if (!$package -or $package.PackageFamilyName -ne 'OpenAI.Codex_2p2nqsd0c76g0') { throw 'Missing official OpenAI.Codex' }
$desktop = Join-Path $package.InstallLocation 'app/ChatGPT.exe'
$runtimeRoot = Join-Path $env:LOCALAPPDATA 'Programs/ACU Runtime'
# The upgrade fixture left only MCP settings. The kernel deliberately ignores
# those for discovery. Expose the installed package's own reader to Runtime
# before its first scan, without creating a fake CLI or changing the desktop PATH.
$reader = @('app/resources/codex.exe', 'resources/codex.exe') | ForEach-Object {
    Join-Path $package.InstallLocation $_
} | Where-Object { Test-Path -LiteralPath $_ -PathType Leaf } | Select-Object -First 1
if (!$reader) { throw 'Installed desktop has no discoverable Codex reader' }

function Send-RuntimeRequest([string]$Path, [hashtable]$Body) {
    $result = Invoke-RestMethod -Uri "$origin$Path" -Headers @{'X-ACU-Token'=$token;Origin=$origin} -Method Post -ContentType 'application/json' -Body ($Body | ConvertTo-Json -Compress) -TimeoutSec 60
    if ($result.error) { throw "Native request rejected at $Path" }
    return $result
}
function Assert-FixtureProvider($Provider, [string]$Stage) {
    $picked = @($Provider.models | Where-Object { $_.id -ceq $model -and $_.on })
    $expected = $Provider.id -ceq $providerId -and !$Provider.off -and $Provider.responses -ceq $base
    Write-Output "$Stage expected local provider=$expected picked model count=$($picked.Count)"
    if (!$expected -or $picked.Count -ne 1) { throw "Missing enabled fixture model at $Stage" }
}
function Get-DesktopControls {
    $script:window = $null
    # Chromium has many processes without a main window. Select a real UIA
    # window belonging to the signed package, preferring the populated one.
    $ids = @(Get-Process -Name ChatGPT -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq $desktop } | Select-Object -ExpandProperty Id)
    $root = [Windows.Automation.AutomationElement]::RootElement
    $best = @()
    foreach ($candidate in $root.FindAll([Windows.Automation.TreeScope]::Children, [Windows.Automation.Condition]::TrueCondition)) {
        try {
            if ($candidate.Current.ProcessId -notin $ids -or $candidate.Current.IsOffscreen) { continue }
            $found = @($candidate.FindAll([Windows.Automation.TreeScope]::Descendants, [Windows.Automation.Condition]::TrueCondition))
            if ($found.Count -le $best.Count) { continue }
            $script:window = $candidate
            $best = $found
        } catch [Windows.Automation.ElementNotAvailableException] {
            continue
        }
    }
    return $best
}
$origin = $null
$token = $null
$fixture = $null
$runtime = $null
try {
    $out = Join-Path $env:RUNNER_TEMP 'acu-local-fixture.txt'
    $fixture = Start-Process python.exe -ArgumentList '-u scripts/windows-chat-fixture.py' -WindowStyle Hidden -PassThru -RedirectStandardOutput $out
    $start = [Diagnostics.ProcessStartInfo]::new((Join-Path $runtimeRoot 'ACU Runtime.exe'))
    $start.UseShellExecute = $false
    $start.WorkingDirectory = $runtimeRoot
    $start.Environment['PATH'] = "$(Split-Path -Parent $reader);$env:PATH"
    $runtime = [Diagnostics.Process]::Start($start)
    $deadline = (Get-Date).AddSeconds(90)
    do {
        Start-Sleep -Seconds 1
        foreach ($listener in @(Get-NetTCPConnection -State Listen -OwningProcess $runtime.Id -ErrorAction SilentlyContinue | Where-Object LocalAddress -eq '127.0.0.1')) {
            $candidate = "http://127.0.0.1:$($listener.LocalPort)"
            try {
                if ((Invoke-RestMethod "$candidate/runtime/status" -TimeoutSec 5).ready) { $origin = $candidate; break }
            } catch {}
        }
    } until ($origin -or (Get-Date) -gt $deadline)
    if (!$origin) { throw 'Runtime not ready' }
    $token = [regex]::Match((Invoke-WebRequest $origin).Content, 'name="acu-token" content="([^"]+)"').Groups[1].Value
    $port = [int](Get-Content $out -First 1)
    if (!$port -or !$token) { throw 'Fixture or Runtime unavailable' }
    $base = "http://127.0.0.1:$port/v1"
    $providerId = 'acu-runtime'
    $model = 'gpt-6.3-astra'
    $ref = "$providerId/$model"
    $saved = Send-RuntimeRequest '/api/provider/save' @{id=$providerId; name='ACU fixture'; new=$true; key='isolated-fixture'; socket='off'; responses=$base; modelsURL="$base/models"; models=@($model)}
    Assert-FixtureProvider ($saved.providers | Where-Object id -CEQ $providerId) 'save'
    $refreshed = Send-RuntimeRequest '/api/provider/models' @{id=$providerId}
    Assert-FixtureProvider $refreshed.provider 'refresh'
    $scan = Send-RuntimeRequest '/api/agents/rescan' @{}
    $native = @($scan.agents | Where-Object id -CEQ 'codex')
    $before = (Invoke-RestMethod "$origin/runtime/status").agents | Where-Object id -CEQ 'codex'
    $option = @($before.modelOptions | Where-Object { $_.ref -ceq $ref -and $_.value })
    Write-Output "rescan native Codex rows=$($native.Count) detected=$($before.detected) exact options=$($option.Count)"
    if ($native.Count -ne 1 -or !$before.detected -or $option.Count -ne 1) { throw 'Codex must expose the exact fixture option before configuration' }
    if ($null -eq $before.loginMode -or $before.loginMode -ne '') { throw 'Expected initial default login mode' }
    Send-RuntimeRequest '/runtime/agents/configure' @{agent='codex';provider=$providerId;model=$model} | Out-Null
    $agent = (Invoke-RestMethod "$origin/runtime/status").agents | Where-Object id -eq 'codex'
    if ($agent.model -cne $option[0].value) { throw 'Desktop model selection changed' }
    Write-Output "Desktop $($package.Version) connected=$($agent.connected) drift=$($agent.driftKind)"
    if (!$agent.connected -or $agent.needsRepair -or $null -eq $agent.loginMode -or $agent.loginMode -ne '') { throw 'Expected healthy default mode' }
    Start-Process explorer.exe -ArgumentList 'shell:AppsFolder\OpenAI.Codex_2p2nqsd0c76g0!App'
    $deadline = (Get-Date).AddSeconds(90)
    do {
        Start-Sleep -Seconds 3
        $controls = @(Get-DesktopControls)
        $newChat = $controls | Where-Object { $_.Current.ControlType -eq [Windows.Automation.ControlType]::Button -and $_.Current.Name -match '^(New chat|新聊天)(\s+Ctrl\+N)?$' } | Select-Object -First 1
    } until ($newChat -or (Get-Date) -gt $deadline)
    $login = @($controls | Where-Object { $_.Current.Name -match '^(Sign in|Continue with ChatGPT|Log in|登录)$' })
    $buttons = @($controls | Where-Object { $_.Current.ControlType -eq [Windows.Automation.ControlType]::Button })
    Write-Output "Official window=$([bool]$window) controls=$($controls.Count) buttons=$($buttons.Count) login prompts=$($login.Count)"
    if (!$window) { throw 'Official desktop window handle unavailable' }
    $known = @($controls | ForEach-Object { $_.Current.Name } | Where-Object { $_ -match '^(New chat|New thread|New conversation|Get started|Continue|Skip|Next|New project|Settings|ACU|magpie|Open folder|Add project|New task|Start a chat|Start a new chat|New ChatGPT chat)(\s*Ctrl\+\w)?$' } | Sort-Object -Unique)
    Write-Output "Recognized desktop controls=$($known -join ', ')"
    $bounds = $window.Current.BoundingRectangle
    $label = $controls | Where-Object {
        $_.Current.Name -match '^(Settings,? )?ACU$' -and !$_.Current.IsOffscreen -and
        $_.Current.BoundingRectangle.Left -lt ($bounds.Left + $bounds.Width / 2) -and $_.Current.BoundingRectangle.Top -gt ($bounds.Top + $bounds.Height / 2)
    }
    Write-Output "New chat available=$([bool]$newChat) lower-left ACU=$([bool]$label)"
    if (!$newChat) { throw 'Official desktop did not expose New chat' }
    $newChat.GetCurrentPattern([Windows.Automation.InvokePattern]::Pattern).Invoke()
    Start-Sleep -Seconds 3
    $focus = [Windows.Automation.AutomationElement]::FocusedElement
    if ($focus.Current.ProcessId -ne $window.Current.ProcessId -or $focus.Current.ControlType -notin @([Windows.Automation.ControlType]::Edit, [Windows.Automation.ControlType]::Document)) { throw 'Desktop composer not focused' }
    [Windows.Forms.SendKeys]::SendWait('ACUwindowprobe{ENTER}')
    $deadline = (Get-Date).AddSeconds(60)
    do {
        Start-Sleep -Seconds 2
        $reply = Get-DesktopControls | Where-Object { !$_.Current.IsOffscreen -and $_.Current.Name -eq 'WindowReplyVerified' }
    } until ($reply -or (Get-Date) -gt $deadline)
    $seen = Select-String -Path $out -SimpleMatch 'received desktop marker on fixture model' -Quiet
    Write-Output "Local fixture received marker=$seen desktop reply visible=$([bool]$reply)"
    if (!$reply -or !$seen -or !$label -or (Test-Path "$env:USERPROFILE/.codex/auth.json")) { throw 'Desktop fixture acceptance incomplete' }
} finally {
    if ($fixture -and !$fixture.HasExited) { $fixture.Kill() }
    if ($origin -and $token) { Send-RuntimeRequest '/runtime/desktop/quit' @{} | Out-Null }
}
