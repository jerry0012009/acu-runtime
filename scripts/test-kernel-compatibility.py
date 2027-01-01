"""Exercise the packaged kernel and Runtime in a disposable user profile.

No real keys, agent launches or paid model requests. Run on release runners.
"""
import hashlib
import http.cookiejar
import json
import os
from pathlib import Path
import plistlib
import re
import socket
import subprocess
import sys
import tempfile
import time
import urllib.request
import threading
import tomllib
import queue
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer


def free_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


kernel, runtime = [str(Path(p).resolve()) for p in sys.argv[1:3]]
native_reference = sys.argv[3:] == ["--native-reference"]
previous_kernel = os.environ.get("ACU_TEST_PREVIOUS_KERNEL") if not native_reference else None
if not native_reference:
    reference = subprocess.check_output(
        [sys.executable, __file__, kernel, runtime, "--native-reference"], text=True, timeout=300)
    expected_picks = json.loads(reference.strip().splitlines()[-1])
flags = {"creationflags": subprocess.CREATE_NO_WINDOW} if os.name == "nt" else {}
listed_images = ["gpt-image-2.5-sunburst-2026-09-08"]
listed_agents = []
added_recommendations = ("gemini-4-neon", "gpt-6.3-astra")
video_submissions = queue.Queue()
chat_submissions = queue.Queue()
class ModelList(BaseHTTPRequestHandler):
    def do_POST(self):
        body=json.loads(self.rfile.read(int(self.headers['Content-Length'])))
        if self.path == "/v1/chat/completions":
            chat_submissions.put((body["model"], self.headers.get("Authorization")))
            data = {"id": "chatcmpl-fixture", "object": "chat.completion", "created": 1, "model": body["model"],
                    "choices": [{"index": 0, "message": {"role": "assistant", "content": "Fixture reply"}, "finish_reason": "stop"}],
                    "usage": {"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2}}
        else:
            assert self.path == "/v1/videos", self.path
            video_submissions.put(body)
            data = {"id": "fixture-" + body["model"], "status": "queued", "model": body["model"]}
        payload = json.dumps(data).encode()
        self.send_response(200);self.send_header('Content-Type','application/json');self.end_headers();self.wfile.write(payload)
    def do_GET(self):
        models=[{"id": "acu-auto"}, {"id": "gpt-6.1-sol", "input_modalities": ["text", "image"]}, {"id":"grok-imagine-video","kind":"video"}, {"id":"grok-imagine-video-1.5","kind":"video"}, *[{"id":model,"kind":"image"} for model in listed_images]]
        models.extend({"id": model} for model in listed_agents)
        if self.path=='/fixture/models': models=[{'id':'clip-a','kind':'video'},{'id':'clip-b','kind':'video'}]
        payload = json.dumps({"data":models}).encode()
        self.send_response(200); self.send_header("Content-Type", "application/json"); self.end_headers(); self.wfile.write(payload)
    def log_message(self, *args):
        pass
vendor = ThreadingHTTPServer(("127.0.0.1", 0), ModelList)
threading.Thread(target=vendor.serve_forever, daemon=True).start()
with tempfile.TemporaryDirectory(prefix="acu-kernel-compat-") as folder:
    root = Path(folder)
    env = os.environ.copy()
    for name in ("USERPROFILE", "HOME", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME",
                 "XDG_DATA_HOME", "XDG_CACHE_HOME", "HERMES_HOME", "CODEX_HOME",
                 "CLAUDE_CONFIG_DIR", "WORKBUDDY_CONFIG_DIR"):
        env[name] = str(root / name)
        Path(env[name]).mkdir()
    (Path(env["CODEX_HOME"]) / "config.toml").write_text(
        'model = "gpt-6.1-sol"\n[mcp_servers.mine]\ncommand = "existing-fixture-mcp"\nargs = []\n')
    (Path(env["HERMES_HOME"]) / "config.yaml").write_text(
        'model:\n  default: fixture\nmcp_servers:\n  mine:\n    command: existing-fixture-mcp\n')
    (Path(env["CLAUDE_CONFIG_DIR"]) / "settings.json").write_text('{}')
    # Inert vendor-install markers: a clean runner has no actual Agent CLIs.
    # New kernels ignore MCP-only leftovers and check for installed agents. This
    # test exercises config APIs, not Agent execution or CLI installation.
    (Path(env["HOME"]) / ".codex/packages/standalone").mkdir(parents=True)
    (Path(env["HERMES_HOME"]) / "hermes-agent").mkdir()
    claude_local = Path(env["HOME"]) / ".claude/local"
    claude_local.mkdir(parents=True)
    (claude_local / ("claude.exe" if os.name == "nt" else "claude")).touch()
    # macOS detects WorkBuddy by its bundle. This inert marker is never launched.
    bundle = Path(env["HOME"]) / "Applications/WorkBuddy.app/Contents"
    bundle.mkdir(parents=True)
    (bundle / "Info.plist").write_bytes(plistlib.dumps({"CFBundleIdentifier": "com.tencent.workbuddy.mac"}))
    env["ACU_KERNEL_PATH"] = kernel
    env["MAGPIE_WEB_KEY"] = env["ACU_KERNEL_KEY"] = "isolated-compatibility-key"
    env["MAGPIE_ADDR"] = "127.0.0.1:" + str(free_port())
    origin = "http://127.0.0.1:" + str(free_port())
    rt = "http://127.0.0.1:" + str(free_port())
    jar = http.cookiejar.CookieJar()
    client = urllib.request.build_opener(urllib.request.ProxyHandler({}),
        urllib.request.HTTPCookieProcessor(jar))

    def request(url, body=None, token=None):
        headers = {"Content-Type": "application/json", "Origin": origin if url.startswith(origin) else rt}
        if token:
            headers["X-ACU-Token"] = token
        data = json.dumps(body).encode() if body is not None else None
        import http.client
        from urllib.parse import urlsplit
        parsed = urlsplit(url)
        probe = urllib.request.Request(url)
        jar.add_cookie_header(probe)
        if probe.has_header("Cookie"):
            headers["Cookie"] = probe.get_header("Cookie")
        connection = http.client.HTTPConnection(parsed.hostname, parsed.port, timeout=480)
        try:
            connection.request("POST" if body is not None else "GET", parsed.path + ("?" + parsed.query if parsed.query else ""), body=data, headers=headers)
            response = connection.getresponse()
            payload = response.read()
            assert response.status == 200, (url, response.status, payload[:500])
            result = json.loads(payload)
            # 0.1.3852 sends each option once, referenced by a field's
            # one-based list and the list's zero-based option indexes.
            if isinstance(result, dict) and "optionLists" in result:
                for agent in result.get("agents", []):
                    for field in agent.get("fields", []):
                        if field.get("list"):
                            field["options"] = [result["options"][i] for i in result["optionLists"][field["list"] - 1]]
            return result
        finally:
            connection.close()

    def wait(url):
        for _ in range(100):
            try:
                return client.open(url, timeout=2).read().decode()
            except OSError:
                time.sleep(0.2)
        raise AssertionError("Local service did not start: " + url)

    def config_files():
        return {str(p.relative_to(root)): hashlib.sha256(p.read_bytes()).hexdigest()
                for p in root.rglob("*") if p.is_file() and p.name in
                ("config.toml", "config.yaml", "mcp.json", ".claude.json")}

    def verify_agent_recommendations(picks, token):
        listed_agents.extend(added_recommendations)
        refreshed = request(origin + "/api/provider/models", {"id": "acu-runtime"})["provider"]
        discovered = {m["id"]: m.get("on", False) for m in refreshed["models"]}
        assert all(model in discovered and not discovered[model] for model in added_recommendations)
        # Providers with a saved list keep their picks on refresh. Enabling
        # the new IDs is the user's existing native provider operation.
        subprocess.run([kernel, "provider", "models", "acu-runtime", *("+" + m for m in added_recommendations)],
                       env=env, check=True, timeout=20, capture_output=True, **flags)
        prepared = request(rt + "/runtime/models/prepare", {"provider": "acu-runtime", "agents": list(picks)}, token)
        assert set(added_recommendations) <= set(prepared["enabled"]), prepared
        for agent, original in picks.items():
            result = request(rt + "/runtime/agents/configure",
                             {"agent": agent, "provider": "acu-runtime", "model": "", "preserve": True}, token)
            actual = next(a for a in result["agents"] if a["id"] == agent)
            assert next((f["value"] for f in actual["fields"] if f["key"] == "model"), None) == original
            catalog = request(rt + "/runtime/models/recommendations/sync",
                              {"agent": agent, "provider": "acu-runtime",
                               "recommended": ["acu-auto", "gpt-6.1-sol", *added_recommendations]}, token)
            visible = {m["id"] for m in catalog["models"] if not any(m.get(k) for k in ("hidden", "kept", "off"))}
            assert {"acu-runtime/" + model for model in added_recommendations} <= visible, agent
        workbuddy = json.loads((Path(env["WORKBUDDY_CONFIG_DIR"]) / "models.json").read_text(encoding="utf-8"))
        if isinstance(workbuddy, dict):
            workbuddy = workbuddy["models"]
        for model in added_recommendations:
            row = next(row for row in workbuddy if row["id"] == "acu-runtime/" + model)
            assert row["url"] == "http://" + env["MAGPIE_ADDR"] + "/v1/chat/completions"
            assert row["apiKey"] and row["apiKey"] != "not-a-real-key"
        for agent, directory, file, route in (
                ("codex", "CODEX_HOME", "config.toml", 'wire_api = "responses"'),
                ("claude", "CLAUDE_CONFIG_DIR", "settings.json", "ANTHROPIC_BASE_URL"),
                ("hermes", "HERMES_HOME", "config.yaml", "chat_completions")):
            config = Path(env[directory]) / file
            for model in (*added_recommendations, "acu-auto"):
                result = request(rt + "/runtime/agents/configure",
                                 {"agent": agent, "provider": "acu-runtime", "model": model}, token)
                field = next(f for a in result["agents"] if a["id"] == agent for f in a["fields"] if f["key"] == "model")
                assert any(o["value"] == field["value"] and o.get("ref") == "acu-runtime/" + model
                           for o in field["options"]), (agent, model)
                written = config.read_text(encoding="utf-8")
                assert route in written and env["MAGPIE_ADDR"] in written and model in written, (agent, model)
                assert "not-a-real-key" not in written

    def verify_agent_wires():
        vendor_base = "http://127.0.0.1:" + str(vendor.server_port) + "/v1"
        request(origin + "/api/provider/save", {"id": "routing-fixture", "name": "Routing fixture",
                "key": "fixture-wire-key", "new": True, "chat": vendor_base, "models": list(added_recommendations)})
        routes = (
            ("responses", {"input": "Fixture prompt"}),
            ("messages", {"max_tokens": 64, "messages": [{"role": "user", "content": "Fixture prompt"}]}),
            ("chat/completions", {"messages": [{"role": "user", "content": "Fixture prompt"}]}),
        )
        for model in added_recommendations:
            for path, body in routes:
                reply = request("http://" + env["MAGPIE_ADDR"] + "/v1/" + path,
                                {**body, "model": "routing-fixture/" + model})
                assert "Fixture reply" in json.dumps(reply), (model, path)
                assert chat_submissions.get(timeout=5) == (model, "Bearer fixture-wire-key")

    processes = []
    with (root / "kernel.log").open("wb") as log:
        def start_kernel(executable):
            proc = subprocess.Popen([executable, "web", "--addr", origin.split("//")[1], "--no-open"],
                                    env=env, stdout=log, stderr=log, **flags)
            processes.append(proc)
            wait(origin + "/?k=" + env["MAGPIE_WEB_KEY"])
            return proc, json.loads(wait("http://" + env["MAGPIE_ADDR"] + "/"))["version"]

        def stop_process(proc):
            proc.terminate()
            try:
                proc.wait(timeout=15)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait(timeout=10)
            processes.remove(proc)

        def saved_picks():
            state = request(origin + "/api/state")
            return {a["id"]: next((f["value"] for f in a["fields"] if f["key"] == "model"), None)
                    for a in state["agents"] if a["id"] in ids and a.get("wired")}

        try:
            # Exercise Runtime's native update-policy commands with the new CLI.
            for args in (("update", "auto", "off", "notify"), ("settings", "set", "autoRestart", "off")):
                subprocess.run([kernel, *args], env=env, check=True, timeout=20, stdout=log, stderr=log, **flags)
            kernel_proc, actual_kernel = start_kernel(previous_kernel or kernel)
            expected_kernel = os.environ.get("ACU_TEST_KERNEL_VERSION") or re.search(r'const kernelVersion = "v([^"]+)"', (Path(__file__).resolve().parent.parent / "kernel_install.go").read_text(encoding="utf-8"))[1]
            if previous_kernel:
                assert actual_kernel == "0.1.5546", actual_kernel
            else:
                assert actual_kernel == expected_kernel, (actual_kernel, expected_kernel)
            models = ["acu-auto", "gpt-6.1-sol", "gpt-image-2.5-sunburst-2026-09-08", "grok-imagine-video", "grok-imagine-video-1.5"]
            request(origin + "/api/provider/save", {"id": "acu-runtime", "name": "ACU fixture",
                "key": "not-a-real-key", "new": True, "chat": "https://acu.best/v1", "modelsURL":"http://127.0.0.1:"+str(vendor.server_port)+"/v1/models", "models": models})
            request(origin + "/api/provider/models", {"id":"acu-runtime"})
            request(origin + "/api/agents/rescan", {})
            ids = ["codex", "claude", "hermes", "workbuddy"]
            agents = {a["id"]: a for a in request(origin + "/api/state")["agents"]}
            processes.append(subprocess.Popen([runtime, "--web", "--listen", rt.split("//")[1], "--kernel-url", origin],
                env=env, stdout=log, stderr=log, **flags))
            token = re.search(r'name="acu-token" content="([^"]+)"', wait(rt))[1]
            picks = {}
            for name in ids:
                assert name in agents and not agents[name].get("cliMissing"), name
                print("Configuring", name, flush=True)
                if native_reference:
                    if name == "workbuddy":
                        result = request(origin + "/api/agents/connect/workbuddy", {})
                    else:
                        field = next(f for f in agents[name]["fields"] if f["key"] == "model")
                        value = next(o["value"] for o in field["options"] if o.get("ref") == "acu-runtime/acu-auto")
                        result = request(origin + "/api/set", {"agent": name, "field": "model", "value": value})
                else:
                    result = request(rt + "/runtime/agents/configure", {
                        "agent": name, "provider": "acu-runtime", "model": "" if name == "workbuddy" else "acu-auto"}, token)
                actual = next(a for a in result["agents"] if a["id"] == name)
                assert actual["wired"], name
                picks[name] = next((f.get("value") for f in actual["fields"] if f["key"] == "model"), None)
            wb_models = (Path(env["WORKBUDDY_CONFIG_DIR"]) / "models.json").read_text(encoding="utf-8")
            assert "acu-auto" in wb_models and "magpie" in wb_models
            # Fresh user: Magpie chooses its API provider without manufacturing
            # a ChatGPT login. This is the same kernel path Runtime delegates.
            codex_config = (Path(env["CODEX_HOME"]) / "config.toml").read_text()
            assert 'model_provider = "magpie"' in codex_config, codex_config
            assert "requires_openai_auth = true" not in codex_config, codex_config
            assert not (Path(env["CODEX_HOME"]) / "auth.json").exists()
            if native_reference:
                print(json.dumps(picks))
                sys.exit(0)
            assert picks == expected_picks, (picks, expected_picks)
            if os.environ.get("PLAYWRIGHT_MODULE") and not previous_kernel:
                subprocess.run(["node", Path(__file__).with_name("test-magpie-sidebar.cjs"), rt], check=True, timeout=90)
            if previous_kernel:
                stop_process(kernel_proc)
                kernel_proc, actual_kernel = start_kernel(kernel)
                assert actual_kernel == expected_kernel
                assert saved_picks() == picks
                assert request(origin + "/api/provider/key", {"id": "acu-runtime"})["key"] == "not-a-real-key"
                print("Previous kernel profile retained on upgrade", flush=True)
            verify_agent_recommendations(picks, token)
            if not previous_kernel:
                # The default stays empty. No signed-in identity is manufactured.
                for mode in (None, 'chatgpt', 'api', 'gateway', ''):
                    if mode is not None:
                        request(rt + '/api/set', {'agent': 'codex', 'field': 'login', 'value': mode}, token)
                    status = next(a for a in request(rt + '/runtime/status')['agents'] if a['id'] == 'codex')
                    expected_mode = mode or ''
                    # The isolated no-account fixture must not manufacture a ChatGPT identity.
                    # Selecting chatgpt may therefore safely fall back to the empty mode.
                    if mode == 'chatgpt':
                        assert status['loginMode'] in ('', 'chatgpt'), status
                    else:
                        assert status['loginMode'] == expected_mode and status['connected'], mode
                    cfg = tomllib.loads((Path(env['CODEX_HOME']) / 'config.toml').read_text(encoding='utf-8'))
                    assert cfg['model_provider'] == 'magpie'
                    assert cfg['model_providers']['magpie']['name'] == 'ACU', mode
                    assert not (Path(env['CODEX_HOME']) / 'auth.json').exists()
                print('Four native login modes, local display name and return to default verified (no account)', flush=True)
            # Switch and disconnect through the same proxy used by the desktop.
            # No separate gateway can be started or stopped by either action.
            service_before = json.loads(wait("http://" + env["MAGPIE_ADDR"] + "/"))
            state = request(origin + "/api/state")
            codex = next(a for a in state["agents"] if a["id"] == "codex")
            picker = next(f["options"] for f in codex["fields"] if f["key"] == "model")
            pick = next(o["value"] for o in picker if o.get("ref") == "acu-runtime/gpt-6.1-sol")
            switched = request(rt + "/api/set", {"agent": "codex", "field": "model", "value": pick}, token)
            assert next(f["value"] for a in switched["agents"] if a["id"] == "codex" for f in a["fields"] if f["key"] == "model") == pick
            disconnected = request(rt + "/kernel/api/agents/disconnect/codex", {}, token)
            assert not next(a for a in disconnected["agents"] if a["id"] == "codex").get("wired", False)
            assert "existing-fixture-mcp" in (Path(env["CODEX_HOME"]) / "config.toml").read_text()
            assert not (Path(env["CODEX_HOME"]) / "auth.json").exists()
            assert json.loads(wait("http://" + env["MAGPIE_ADDR"] + "/"))["pid"] == service_before["pid"]
            request(rt + "/runtime/agents/configure", {"agent":"codex", "provider":"acu-runtime", "model":"acu-auto"}, token)
            # Explicit Magpie API choice is available and uses its native API.
            request(origin + "/api/set", {"agent": "codex", "field": "login", "value": "api"})
            status = request(rt + "/runtime/status")
            assert status["ready"] and len([a for a in status["agents"] if a["connected"]]) == 4
            old_image = "acu-runtime/gpt-image-2.5-sunburst-2026-09-08"
            request(rt + "/runtime/capabilities", {"provider":"acu-runtime", "modelsOnly":True, "imageGen":old_image}, token)
            listed_images.extend(["gpt-image-2.6-sunburst", "gpt-image-2.6-flare"])
            cached = request(rt + "/runtime/capabilities?provider=acu-runtime")
            assert not any("2.6" in m["id"] for m in cached["imageModels"]), cached
            refreshed = request(rt + "/runtime/capabilities/refresh", {"provider":"acu-runtime"}, token)
            assert {"acu-runtime/gpt-image-2.6-sunburst", "acu-runtime/gpt-image-2.6-flare"}.issubset({m["id"] for m in refreshed["imageModels"]}), refreshed
            assert refreshed["imageGen"] == old_image, refreshed
            assert refreshed["videoDefaultSupported"],refreshed
            assert {m["id"] for m in refreshed["videoModels"]} == {"acu-runtime/grok-imagine-video","acu-runtime/grok-imagine-video-1.5"}
            for video_pick in ("acu-runtime/grok-imagine-video-1.5", ""):
                before=config_files()
                saved=request(rt+"/runtime/capabilities",{"provider":"acu-runtime","modelsOnly":True,"videoGen":video_pick},token)
                assert saved["videoGen"]==video_pick and request(origin+"/api/settings").get("videoGen","")==video_pick,saved
                assert config_files()==before
            # Native defaults may use another provider; an explicit model wins
            # without rewriting that saved default or Agent configuration.
            request(origin+'/api/provider/save',{'id':'video-fixture','name':'Video fixture','new':True,'key':'fixture-key','chat':'http://127.0.0.1:'+str(vendor.server_port)+'/v1','modelsURL':'http://127.0.0.1:'+str(vendor.server_port)+'/fixture/models','models':['clip-a','clip-b']})
            request(origin+'/api/provider/models',{'id':'video-fixture'})
            saved=request(rt+'/runtime/capabilities',{'provider':'acu-runtime','modelsOnly':True,'videoGen':'video-fixture/clip-a'},token)
            assert saved['videoGen']=='video-fixture/clip-a',saved
            gateway_url='http://'+env['MAGPIE_ADDR']
            request(gateway_url+'/v1/videos',{'prompt':'fixture','seconds':'2'})
            assert video_submissions.get(timeout=5)['model']=='clip-a'
            request(gateway_url+'/v1/videos',{'model':'video-fixture/clip-b','prompt':'fixture','seconds':'2'})
            assert video_submissions.get(timeout=5)['model']=='clip-b'
            assert request(origin+'/api/settings')['videoGen']=='video-fixture/clip-a'
            request(rt+'/runtime/capabilities',{'provider':'acu-runtime','modelsOnly':True,'videoGen':''},token)
            request(rt + "/runtime/capabilities", {"provider":"acu-runtime", "modelsOnly":True, "imageGen":""}, token)
            for name, kind in (("acu-vision", "vision"), ("acu-image", "image")):
                request(origin + "/api/library/servers/save", {"old":"", "server":{
                    "name":name, "transport":"http", "url":"http://127.0.0.1:3425/mcp/magpie/"+kind,
                    "note":"ACU Runtime recommended tools v1", "agents":["codex"], "local":True,
                    "startupTimeout":73, "disabledTools":["generate_video"] if kind == "image" else []}})
            request(origin + "/api/library/servers/save", {"old":"", "server":{
                "name":"acu-free-search", "transport":"stdio", "command":"old-fixture-uvx",
                "args":["--from", "duckduckgo-mcp-server[browser]==0.7.0", "duckduckgo-mcp-server"],
                "note":"ACU Runtime recommended tools v1", "agents":["hermes"], "local":True}})
            body = {"provider": "acu-runtime", "agents": ids}
            applied = request(rt + "/runtime/capabilities", body, token)
            repeated = request(rt + "/runtime/capabilities", body, token)
            owned = [s for s in request(origin + "/api/library")["servers"]
                     if s.get("note") == "ACU Runtime recommended tools v1"]
            legacy = next(s for s in owned if s["name"] == "acu-free-search")
            assert not legacy.get("agents"), legacy
            owned = [s for s in owned if s["name"] != "acu-free-search"]
            assert {s["name"] for s in owned} == {"acu-image", "acu-vision", "acu-search", "acu-video-reader"}, owned
            for tool in owned:
                assert set(tool["agents"]) == set(ids), tool
                if tool["name"] in ("acu-vision", "acu-image"):
                    assert tool["startupTimeout"] == 73 and tool["local"], tool
                if tool["name"] == "acu-image":
                    assert tool["disabledTools"] == ["generate_video"], tool
            assert repeated["vision"] == "acu-runtime/gpt-6.1-sol" or repeated["visionAuto"], repeated
            assert repeated["imageGen"] == "" and repeated["imageGenAuto"], repeated
            assert repeated["searchReady"]
            assert repeated["videoReadingReady"]
            assert {"acu-runtime/grok-imagine-video", "acu-runtime/grok-imagine-video-1.5", "video-fixture/clip-a", "video-fixture/clip-b"}.issubset({m["id"] for m in repeated["videoModels"]}), repeated
            assert not repeated["videoEnabled"], repeated
            enabled = request(rt + "/runtime/capabilities", {"provider":"acu-runtime","videoEnabled":True}, token)
            assert enabled["videoEnabled"], enabled
            current_image = next(s for s in request(origin+"/api/library")["servers"] if s["name"]=="acu-image")
            assert not current_image.get("disabledTools") and current_image["startupTimeout"]==73 and set(current_image["agents"])==set(ids), current_image
            assert "mcp_servers.mine" in (Path(env["CODEX_HOME"]) / "config.toml").read_text()
            before = config_files()
            changed = request(rt + "/runtime/capabilities", {"provider": "acu-runtime", "modelsOnly": True, "vision": "off"}, token)
            assert changed["vision"] == "off" and config_files() == before
            # Native stdio definitions and ACU names must survive real agent sync.
            for tool in owned:
                assert tool["transport"] == "stdio", tool
                if tool["name"]=="acu-video-reader":
                    assert not tool.get("args") and "acu-video-mcp" in tool["command"], tool
                else:
                    assert tool["args"][0] == "mcp", tool
                assert Path(tool["command"]).is_file(), tool
                proc = subprocess.Popen([tool["command"], *tool.get("args",[])], stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=log, text=True, env=env, **flags)
                replies = queue.Queue()
                threading.Thread(target=lambda: [replies.put(line) for line in proc.stdout], daemon=True).start()
                def rpc(message):
                    proc.stdin.write(json.dumps(message)+'\n'); proc.stdin.flush()
                    if 'id' not in message:
                        return ''
                    while True:
                        line = replies.get(timeout=30)
                        if json.loads(line).get('id') == message['id']:
                            return line
                try:
                    rpc({"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"fixture","version":"1"}}})
                    rpc({"jsonrpc":"2.0","method":"notifications/initialized"})
                    data = rpc({"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}})
                finally:
                    proc.terminate(); proc.wait(timeout=10)
                for expected in {"acu-image": ["generate_image", "generation_result"],
                                 "acu-vision": ["analyze_image"], "acu-search": ["web_search", "web_fetch"],
                                 "acu-video-reader": ["video_watch", "video_info", "video_detail"]}[tool["name"]]:
                    assert expected in data, (tool["name"], data[:500])
            verify_agent_wires()
            if previous_kernel:
                configured = saved_picks()
                stop_process(kernel_proc)
                _, rollback_version = start_kernel(previous_kernel)
                assert rollback_version == "0.1.5546"
                assert saved_picks() == configured
                assert request(origin + "/api/provider/key", {"id": "acu-runtime"})["key"] == "not-a-real-key"
                print("Candidate profile readable by previous kernel", flush=True)
            print(json.dumps({"runtime": status["version"], "kernel": actual_kernel, "fourAgentsConfigured": True,
                "kernelPolicyCLI": True, "existingCatalogRefresh": True, "repeatNoDuplicates": True, "existingMCPPreserved": True, "legacyMigration": True,
                "sharedModels": True, "modelOnlySavePreservesAgentFiles": True, "fourMCPToolLists": True,
                "freshCodexUsesAPIWithoutChatGPTAccount": True, "recommendedAgentModelsAndProtocols": True}))
        except Exception:
            time.sleep(0.5)
            log.flush()
            print((root / "kernel.log").read_text(errors="replace")[-8000:], file=sys.stderr)
            raise
        finally:
            for proc in reversed(processes[:]):
                stop_process(proc)
vendor.shutdown()
