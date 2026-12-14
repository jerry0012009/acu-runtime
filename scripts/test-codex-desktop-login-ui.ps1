param(
    [Parameter(Mandatory = $true)][string]$RuntimeRoot,
    [Parameter(Mandatory = $true)][string]$RuntimeVersion
)

$ErrorActionPreference = 'Stop'
$outputRoot = Join-Path $env:RUNNER_TEMP 'acu-codex-desktop-login-ui'
New-Item -ItemType Directory -Force -Path $outputRoot | Out-Null
$script:evidence = [ordered]@{
    runtime = [ordered]@{}
    chatGPT = [ordered]@{}
    setup = [ordered]@{}
    ui = @()
    attempts = @()
    errors = @()
}

function Save-Evidence {
    $script:evidence | ConvertTo-Json -Depth 14 | Set-Content -LiteralPath (Join-Path $outputRoot 'result.json') -Encoding utf8
}

function Add-Error([string]$Message) {
    $script:evidence.errors += $Message
    Save-Evidence
}

function Sanitize([string]$Text) {
    if (!$Text) { return '' }
    $Text -replace 'https?://\S+', '<url>' -replace '[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}', '<email>' -replace '\b[A-Z0-9]{4,8}(?:-[A-Z0-9]{4,8}){1,4}\b', '<code>'
}

function Get-PortSnapshot([string]$Label) {
    $connections = @(Get-NetTCPConnection -LocalPort 1455,1457 -State Listen -ErrorAction SilentlyContinue)
    return [ordered]@{
        label = $Label
        ports = @($connections | ForEach-Object {
            $process = Get-Process -Id $_.OwningProcess -ErrorAction SilentlyContinue
            [ordered]@{
                address = $_.LocalAddress
                port = $_.LocalPort
                pid = $_.OwningProcess
                process = if ($process) { $process.ProcessName } else { '' }
            }
        })
    }
}

function Get-ProcessSnapshot([string]$Label) {
    $names = 'Codex', 'ChatGPT', 'OpenAI', 'codex', 'msedge', 'WebViewHost'
    $processInfo = @(Get-CimInstance Win32_Process -ErrorAction SilentlyContinue | Where-Object { $names -contains $_.Name -or $_.Name -match '(?i)codex|chatgpt|openai|webview' })
    return [ordered]@{
        label = $Label
        processes = @(Get-Process -ErrorAction SilentlyContinue | Where-Object { $names -contains $_.ProcessName } | ForEach-Object {
            $info = $processInfo | Where-Object ProcessId -eq $_.Id | Select-Object -First 1
            [ordered]@{
                pid = $_.Id
                name = $_.ProcessName
                hasWindow = $_.MainWindowHandle -ne 0
                parentPid = if ($info) { $info.ParentProcessId } else { $null }
                command = if ($info) { Sanitize $info.CommandLine } else { '' }
            }
        })
    }
}

function Get-RuntimeOrigin {
    $deadline = (Get-Date).AddSeconds(90)
    do {
        foreach ($process in @(Get-Process -Name 'ACU Runtime' -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq (Join-Path $RuntimeRoot 'ACU Runtime.exe') })) {
            foreach ($connection in @(Get-NetTCPConnection -OwningProcess $process.Id -State Listen -ErrorAction SilentlyContinue | Where-Object LocalAddress -eq '127.0.0.1')) {
                try {
                    $candidate = "http://127.0.0.1:$($connection.LocalPort)"
                    $status = Invoke-RestMethod -Uri "$candidate/runtime/status" -TimeoutSec 3
                    if ($status.version -eq $RuntimeVersion -and $status.ready) {
                        return [ordered]@{ origin = $candidate; status = $status; pid = $process.Id }
                    }
                } catch {}
            }
        }
        Start-Sleep -Milliseconds 500
    } until ((Get-Date) -gt $deadline)
    throw 'Published Runtime did not reach ready state'
}

function Invoke-Json([string]$Uri, [string]$Method = 'GET', [hashtable]$Body = $null, [string]$Token = '') {
    $params = @{ Uri = $Uri; Method = $Method; TimeoutSec = 20 }
    if ($Token) { $params.Headers = @{ 'X-ACU-Token' = $Token } }
    if ($Body) {
        $params.ContentType = 'application/json'
        $params.Body = ($Body | ConvertTo-Json -Depth 8 -Compress)
    }
    return Invoke-RestMethod @params
}

function Get-UiWindows {
    $root = [System.Windows.Automation.AutomationElement]::RootElement
    $condition = [System.Windows.Automation.Condition]::TrueCondition
    $targetPids = @(Get-Process -ErrorAction SilentlyContinue | Where-Object { $_.ProcessName -match '(?i)ChatGPT|Codex|OpenAI' } | Select-Object -ExpandProperty Id)
    return @($root.FindAll([System.Windows.Automation.TreeScope]::Children, $condition) | Where-Object {
        $_.Current.Name -match 'ChatGPT|Codex|OpenAI' -or $targetPids -contains $_.Current.ProcessId
    })
}

function Dump-UiElement($Element, [int]$Depth = 0) {
    if (!$Element -or $Depth -gt 10) { return @() }
    $rows = @()
    try {
        $name = Sanitize $Element.Current.Name
        $type = $Element.Current.ControlType.ProgrammaticName
        if ($name -or $type -match 'Window|Button|Edit|Hyperlink|Text') {
            $rows += [ordered]@{
                depth = $Depth
                type = $type
                name = $name
                automationId = Sanitize $Element.Current.AutomationId
                processId = $Element.Current.ProcessId
            }
        }
        foreach ($child in @($Element.FindAll([System.Windows.Automation.TreeScope]::Children, [System.Windows.Automation.Condition]::TrueCondition))) {
            $rows += Dump-UiElement $child ($Depth + 1)
        }
    } catch {}
    return $rows
}

$script:OfficialAccountPattern = '(?i)^(continue to sign in|continue with chatgpt|sign in with chatgpt|log in with chatgpt|continue with your chatgpt account|sign in with your chatgpt account)$'
$script:ProviderEntryPattern = '(?i)another way|api key|bedrock|google cloud|gateway|custom provider|azure|vertex|back$'

function Get-InitialButtons {
    $rows = @()
    foreach ($window in Get-UiWindows) {
        foreach ($row in Dump-UiElement $window) {
            if ($row.type -match 'Button|Hyperlink') { $rows += $row }
        }
    }
    return $rows
}

function Wait-OfficialAccountControl([int]$Seconds = 45) {
    # Chromium builds the web accessibility tree lazily; poll until the page
    # content is exposed or the time is up.
    $deadline = (Get-Date).AddSeconds($Seconds)
    do {
        $found = Find-LoginButton
        if ($found) { return $found }
        Start-Sleep -Seconds 2
    } until ((Get-Date) -gt $deadline)
    return $null
}

function Find-LoginButton {
    # Only an official ChatGPT account control qualifies. Provider entries
    # (API key, cloud, gateway) and "Sign in another way" are never clicked.
    $scope = [System.Windows.Automation.TreeScope]::Descendants
    $buttonCondition = [System.Windows.Automation.PropertyCondition]::new(
        [System.Windows.Automation.AutomationElement]::ControlTypeProperty,
        [System.Windows.Automation.ControlType]::Button
    )
    foreach ($window in Get-UiWindows) {
        foreach ($element in @($window.FindAll($scope, $buttonCondition))) {
            $name = [string]$element.Current.Name
            if ($name -match $script:OfficialAccountPattern -and $name -notmatch $script:ProviderEntryPattern) {
                return $element
            }
        }
    }
    return $null
}

function Save-Screenshot([string]$Label) {
    try {
        Add-Type -AssemblyName System.Windows.Forms, System.Drawing
        $bounds = [System.Windows.Forms.SystemInformation]::VirtualScreen
        $bitmap = New-Object System.Drawing.Bitmap $bounds.Width, $bounds.Height
        $graphics = [System.Drawing.Graphics]::FromImage($bitmap)
        $graphics.CopyFromScreen($bounds.Location, [System.Drawing.Point]::Empty, $bounds.Size)
        $path = Join-Path $outputRoot "$Label.png"
        $bitmap.Save($path, [System.Drawing.Imaging.ImageFormat]::Png)
        $graphics.Dispose(); $bitmap.Dispose()
        return [IO.Path]::GetFileName($path)
    } catch {
        return "screenshot failed: $(Sanitize $_.Exception.Message)"
    }
}

function Invoke-LoginAttempt([string]$Label) {
    $beforePorts = Get-PortSnapshot "$Label-before"
    $beforeProcesses = Get-ProcessSnapshot "$Label-before"
    $button = Wait-OfficialAccountControl
    $initialButtons = @(Get-InitialButtons)
    $initialScreenshot = Save-Screenshot "$Label-initial"
    $targetRect = ''
    if ($button) { $targetRect = [string]$button.Current.BoundingRectangle }
    $clicked = $false
    $clickError = ''
    $patternUsed = ''
    if ($button) {
        try {
            $pattern = $button.GetCurrentPattern([System.Windows.Automation.InvokePattern]::Pattern)
            $pattern.Invoke()
            $clicked = $true
            $patternUsed = 'InvokePattern'
        } catch {
            try {
                $legacy = $button.GetCurrentPattern([System.Windows.Automation.LegacyIAccessiblePattern]::Pattern)
                $legacy.DoDefaultAction()
                $clicked = $true
                $patternUsed = 'LegacyIAccessiblePattern'
            } catch {
                $clickError = Sanitize $_.Exception.Message
            }
        }
    }
    Start-Sleep -Seconds 8
    $afterPorts = Get-PortSnapshot "$Label-after"
    $afterProcesses = Get-ProcessSnapshot "$Label-after"
    $windowDump = @()
    foreach ($window in Get-UiWindows) {
        $windowDump += Dump-UiElement $window
    }
    $script:evidence.ui += [ordered]@{
        label = $Label
        initialButtons = $initialButtons
        initialScreenshot = $initialScreenshot
        officialAccountControlFound = [bool]$button
        clickedControlName = if ($button) { Sanitize $button.Current.Name } else { '' }
        clickedControlRect = $targetRect
        loginButtonFound = [bool]$button
        loginButtonName = if ($button) { Sanitize $button.Current.Name } else { '' }
        clicked = $clicked
        patternUsed = $patternUsed
        clickError = $clickError
        windows = $windowDump
    }
    $script:evidence.attempts += [ordered]@{
        label = $Label
        beforePorts = $beforePorts
        afterPorts = $afterPorts
        beforeProcesses = $beforeProcesses
        afterProcesses = $afterProcesses
        clicked = $clicked
        loginServerStarted = @($afterPorts.ports | Where-Object { $_.port -in 1455, 1457 }).Count -gt 0
    }
    Save-Evidence
}

function Invoke-CancelAttempt([string]$Label) {
    # Press the official "Cancel sign-in" button, then record whether the
    # callback listener is released.
    $cancel = $null
    $deadline = (Get-Date).AddSeconds(20)
    do {
        foreach ($window in Get-UiWindows) {
            $condition = [System.Windows.Automation.PropertyCondition]::new([System.Windows.Automation.AutomationElement]::NameProperty, 'Cancel sign-in')
            $cancel = $window.FindFirst([System.Windows.Automation.TreeScope]::Descendants, $condition)
            if ($cancel) { break }
        }
        if (!$cancel) { Start-Sleep -Seconds 1 }
    } until ($cancel -or (Get-Date) -gt $deadline)
    $invoked = $false
    $cancelError = ''
    if ($cancel) {
        try {
            $cancel.GetCurrentPattern([System.Windows.Automation.InvokePattern]::Pattern).Invoke()
            $invoked = $true
        } catch { $cancelError = Sanitize $_.Exception.Message }
    }
    Start-Sleep -Seconds 6
    $script:evidence.attempts += [ordered]@{
        label = $Label
        cancelControlFound = [bool]$cancel
        cancelInvoked = $invoked
        cancelError = $cancelError
        afterPorts = Get-PortSnapshot "$Label-after"
        screenshot = Save-Screenshot $Label
    }
    Save-Evidence
}

function Start-ChatGPT {
    $command = Start-Process explorer.exe -ArgumentList 'shell:AppsFolder\OpenAI.Codex_2p2nqsd0c76g0!App' -PassThru
    Start-Sleep -Seconds 30
    return $command
}

function Stop-ChatGPT {
    foreach ($name in 'Codex', 'ChatGPT', 'OpenAI') {
        foreach ($process in @(Get-Process -Name $name -ErrorAction SilentlyContinue)) {
            & taskkill.exe /PID $process.Id /T /F | Out-Null
        }
    }
    Start-Sleep -Seconds 3
}

function Start-FixtureServer {
    $scriptPath = Join-Path $outputRoot 'fixture.py'
    @'
from http.server import BaseHTTPRequestHandler, HTTPServer
import json
class Handler(BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path.endswith('/models'):
            body = json.dumps({"data": [{"id": "acu-auto"}]}).encode()
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
            return
        self.send_response(404)
        self.end_headers()
    def log_message(self, *_):
        pass
server = HTTPServer(("127.0.0.1", 0), Handler)
print(server.server_port, flush=True)
server.serve_forever()
'@ | Set-Content -LiteralPath $scriptPath -Encoding utf8
    $stdout = Join-Path $outputRoot 'fixture.stdout'
    $process = Start-Process python.exe -ArgumentList @('-u', $scriptPath) -WindowStyle Hidden -PassThru -RedirectStandardOutput $stdout
    $deadline = (Get-Date).AddSeconds(20)
    do {
        $line = Get-Content -LiteralPath $stdout -ErrorAction SilentlyContinue | Select-Object -First 1
        if ($line -match '^\d+$') { return [ordered]@{ process = $process; port = [int]$line } }
        Start-Sleep -Milliseconds 200
    } until ((Get-Date) -gt $deadline)
    throw 'Fixture model endpoint did not start'
}

try {
    Add-Type -AssemblyName UIAutomationClient
    Add-Type -AssemblyName UIAutomationTypes
    $appx = $null
    $packageDeadline = (Get-Date).AddSeconds(90)
    do {
        $appx = Get-AppxPackage -Name OpenAI.Codex | Select-Object -First 1
        if (!$appx) { Start-Sleep -Seconds 2 }
    } until ($appx -or (Get-Date) -gt $packageDeadline)
    if (!$appx) { throw 'OpenAI.Codex package is not installed' }
    $manifest = Get-AppxPackageManifest -Package $appx | Select-Object -ExpandProperty Package
    $script:evidence.chatGPT = [ordered]@{
        packageVersion = [string]$appx.Version
        packageIdentity = [string]$appx.Name
        publisher = [string]$appx.Publisher
        architecture = [string]$appx.Architecture
        installLocation = [IO.Path]::GetFileName($appx.InstallLocation)
        manifestEntryPoint = [string]$manifest.Applications.Application.EntryPoint
    }
    Save-Evidence

    $runtime = Start-Process -FilePath (Join-Path $RuntimeRoot 'ACU Runtime.exe') -WorkingDirectory $RuntimeRoot -WindowStyle Hidden -PassThru
    $runtimeInfo = Get-RuntimeOrigin
    $origin = $runtimeInfo.origin
    $html = (Invoke-WebRequest -UseBasicParsing -Uri $origin -TimeoutSec 5).Content
    $token = [regex]::Match($html, 'name="acu-token" content="([^"]+)"').Groups[1].Value
    $env:CODEX_HOME = Join-Path $env:RUNNER_TEMP 'acu-codex-desktop-home'
    New-Item -ItemType Directory -Force -Path $env:CODEX_HOME | Out-Null
    Start-ChatGPT | Out-Null
    Stop-ChatGPT
    $before = Invoke-Json "$origin/runtime/status"
    $configure = $null
    $enabled = $before
    $disabled = $before
    try {
        $fixture = Start-FixtureServer
        $base = "http://127.0.0.1:$($fixture.port)"
        $providerBody = @{
            id = 'acu-runtime'
            name = 'ACU isolated fixture'
            key = 'fixture-key'
            new = $true
            chat = "$base/v1"
            responses = "$base/v1"
            anthropic = $base
            modelsURL = "$base/v1/models"
            models = @('acu-auto')
        }
        Invoke-Json "$origin/kernel/api/provider/save" 'POST' $providerBody | Out-Null
        Invoke-Json "$origin/kernel/api/provider/models" 'POST' @{ id = 'acu-runtime' } | Out-Null
        $configure = Invoke-Json "$origin/runtime/agents/configure" 'POST' @{ agent = 'codex'; provider = 'acu-runtime'; model = 'acu-auto' } $token
        $enabled = Invoke-Json "$origin/runtime/status"
        Invoke-Json "$origin/kernel/api/agents/disconnect/codex" 'POST' @{} $token | Out-Null
        $disabled = Invoke-Json "$origin/runtime/status"
    } catch {
        Add-Error "isolated Runtime setup: $($_.Exception.Message)"
    }
    $script:evidence.runtime = [ordered]@{
        version = $runtimeInfo.status.version
        kernelVersion = $(try { (Invoke-RestMethod 'http://127.0.0.1:3425/' -TimeoutSec 5).version } catch { "unavailable: $($_.Exception.Message)" })
        ready = $runtimeInfo.status.ready
        beforeCodex = @($before.agents | Where-Object id -eq 'codex' | Select-Object detected,connected,configFound,canConnect)
        configureResult = @($configure.agents | Where-Object id -eq 'codex' | Select-Object wired,drift)
        afterConfigureCodex = @($enabled.agents | Where-Object id -eq 'codex' | Select-Object detected,connected,configFound,canConnect)
        afterDisconnectCodex = @($disabled.agents | Where-Object id -eq 'codex' | Select-Object detected,connected,configFound,canConnect)
    }
    Save-Evidence

    Start-ChatGPT | Out-Null
    Invoke-LoginAttempt 'runtime-running-after-disconnect'
    Invoke-CancelAttempt 'runtime-running-cancel'
    Invoke-LoginAttempt 'runtime-running-retry-after-cancel'
    Stop-ChatGPT
    Start-ChatGPT | Out-Null
    Invoke-LoginAttempt 'runtime-running-reopen'
    Stop-ChatGPT

    if ($runtime -and !$runtime.HasExited) {
        & taskkill.exe /PID $runtime.Id /T /F | Out-Null
        Start-Sleep -Seconds 4
    }
    Start-ChatGPT | Out-Null
    Invoke-LoginAttempt 'runtime-stopped'
    Stop-ChatGPT
} catch {
    Add-Error $_.Exception.Message
    throw
} finally {
    Stop-ChatGPT
    if ($runtime -and !$runtime.HasExited) { & taskkill.exe /PID $runtime.Id /T /F | Out-Null }
    if ($fixture -and $fixture.process -and !$fixture.process.HasExited) { & taskkill.exe /PID $fixture.process.Id /T /F | Out-Null }
    Save-Evidence
}
Get-Content -LiteralPath (Join-Path $outputRoot 'result.json') -Raw
