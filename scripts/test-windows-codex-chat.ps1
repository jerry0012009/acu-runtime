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
function Show-DesktopState($Controls) {
    # Only short UI captions on this disposable profile. Never dump a UI tree,
    # URLs, paths, account fields, chat contents or the Runtime session.
    $captions = @($Controls | Where-Object {
        $_.Current.ControlType -in @([Windows.Automation.ControlType]::Button, [Windows.Automation.ControlType]::Text) -and
        !$_.Current.IsOffscreen -and $_.Current.Name -cmatch '^[A-Za-z][A-Za-z ,!?()\x27+-]{0,62}$' -and $_.Current.Name -notmatch '[a-z]{24}'
    } | ForEach-Object { $_.Current.Name } | Sort-Object -Unique | Select-Object -First 24)
    Write-Host "Desktop captions before send=$($captions -join ' | ')"
}
function Select-FixtureRole($Role) {
    # Chromium may expose the caption as a child of a radio or list item.
    $item = $Role
    for ($i = 0; $i -lt 3 -and $item -and $item.Current.ProcessId -eq $window.Current.ProcessId; $i++) {
        $action = $null
        if ($item.TryGetCurrentPattern([Windows.Automation.SelectionItemPattern]::Pattern, [ref]$action)) {
            $action.Select()
            return
        }
        if ($item.TryGetCurrentPattern([Windows.Automation.InvokePattern]::Pattern, [ref]$action)) {
            $action.Invoke()
            return
        }
        if ($item.TryGetCurrentPattern([Windows.Automation.TogglePattern]::Pattern, [ref]$action)) {
            if ($action.Current.ToggleState -eq [Windows.Automation.ToggleState]::Off) { $action.Toggle() }
            return
        }
        $item = [Windows.Automation.TreeWalker]::ControlViewWalker.GetParent($item)
    }
    throw 'No selection action for the fixture role'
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
    $visited = @{}
    $roleSelected = $false
    do {
        Start-Sleep -Seconds 3
        $controls = @(Get-DesktopControls)
        $buttons = @($controls | Where-Object { $_.Current.ControlType -eq [Windows.Automation.ControlType]::Button -and $_.Current.IsEnabled -and !$_.Current.IsOffscreen })
        $newChat = $buttons | Where-Object { $_.Current.Name -match '^(New chat|新聊天)(\s*Ctrl\+N)?$' } | Select-Object -First 1
        if ($newChat) { break }
        $forward = @($buttons | Where-Object { $_.Current.Name -ceq 'Continue' })
        $screen = ($controls | ForEach-Object { $_.Current.Name }) -join ' '
        if ($screen.Contains('Leave a note on my Desktop') -and $screen -notmatch 'sign in|log in|login|accept|agree|terms|grant|authorize|permission|password|email|api key|subscribe|purchase|trust this') {
            $skip = $buttons | Where-Object { $_.Current.Name -ceq 'Skip' } | Select-Object -First 1
            if ($skip) {
                $skip.GetCurrentPattern([Windows.Automation.InvokePattern]::Pattern).Invoke()
                Write-Output 'Skipped official desktop product tour'
                continue
            }
        }
        if ($screen.Contains('Which best describes your work?')) {
            if (!$roleSelected) {
                $role = $controls | Where-Object { $_.Current.Name -ceq 'Engineering' -and !$_.Current.IsOffscreen } | Select-Object -First 1
                if (!$role) { continue }
                Select-FixtureRole $role
                $roleSelected = $true
                Write-Output 'Selected Engineering on disposable desktop onboarding'
                continue
            }
            if ($forward.Count -eq 1 -and !$visited.ContainsKey('role')) {
                $visited['role'] = $true
                $forward[0].GetCurrentPattern([Windows.Automation.InvokePattern]::Pattern).Invoke()
                Write-Output 'Advanced past desktop work selection'
            }
            continue
        }
        if ($forward.Count -eq 1 -and $visited.Count -lt 4 -and !$visited.ContainsKey($screen) -and
            $screen -notmatch 'sign in|log in|login|accept|agree|terms|grant|authorize|permission|password|email|api key|subscribe|purchase|trust this') {
            Show-DesktopState $controls
            $visited[$screen] = $true
            $forward[0].GetCurrentPattern([Windows.Automation.InvokePattern]::Pattern).Invoke()
        }
    } until ($newChat -or (Get-Date) -gt $deadline)
    Show-DesktopState $controls
    $login = @($controls | Where-Object { $_.Current.Name -match '^(Sign in|Continue with ChatGPT|Log in|登录)$' })
    $buttons = @($controls | Where-Object { $_.Current.ControlType -eq [Windows.Automation.ControlType]::Button })
    Write-Output "Official window=$([bool]$window) controls=$($controls.Count) buttons=$($buttons.Count) login prompts=$($login.Count)"
    if (!$window) { throw 'Official desktop window handle unavailable' }
    $bounds = $window.Current.BoundingRectangle
    $label = $controls | Where-Object {
        $_.Current.Name -match '^(Settings,? )?ACU$' -and !$_.Current.IsOffscreen -and
        $_.Current.BoundingRectangle.Left -lt ($bounds.Left + $bounds.Width / 2) -and $_.Current.BoundingRectangle.Top -gt ($bounds.Top + $bounds.Height / 2)
    }
    Write-Output "New chat available=$([bool]$newChat) lower-left ACU=$([bool]$label)"
    if (!$newChat) { throw 'Official desktop did not expose New chat' }
    $newChat.GetCurrentPattern([Windows.Automation.InvokePattern]::Pattern).Invoke()
    $deadline = (Get-Date).AddSeconds(15)
    do {
        Start-Sleep -Milliseconds 500
        $focus = [Windows.Automation.AutomationElement]::FocusedElement
        $composer = $focus.Current.ProcessId -eq $window.Current.ProcessId -and $focus.Current.ControlType -in @([Windows.Automation.ControlType]::Edit, [Windows.Automation.ControlType]::Document)
    } until ($composer -or (Get-Date) -gt $deadline)
    if (!$composer) { throw 'Desktop composer not focused' }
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
