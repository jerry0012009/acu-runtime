// SPDX-License-Identifier: LGPL-3.0-only
// ACU's headless entry point. Use PI-Desktop's own turn, permission and
// persistence services, without starting Electron or a listening socket.
import { createInterface } from 'node:readline';
import { join } from 'node:path';
import { HostProcess } from '@host/host-process.ts';
import { AgentSidecar } from '@host/agent-sidecar.ts';
import { RuntimeService } from '@host/runtime-service.ts';

const root = import.meta.dirname;
const dataDir = process.env.PI_DESKTOP_DATA_DIR;
const onStderr = () => {};
const binaryPath = join(root, 'bin', 'pi-desktop-host-core' + (process.platform === 'win32' ? '.exe' : ''));
const host = new HostProcess({ binaryPath, dataDir, onStderr });
await host.handshake();
await host.call('session.recoverInflightMessages');
const sidecar = new AgentSidecar({ launch: { command: process.execPath, args: [join(root, 'agent-runtime', 'sidecar.js')] }, onStderr });
sidecar.setHost(host);
await sidecar.call('sidecar.configure', { hostBinary: binaryPath, dataDir });

let provider;
const launch = {
  async resolve(sessionId, { projectPath }) {
    const { effective: commandShell } = await host.call('commandShells.list');
    return {
      providerId: provider.id, modelId: provider.modelId, projectPath,
      sidecarParams: { sessionId, mode: 'agent', thinkingLevel: 'off', provider, projectPath, commandShell,
        scratchDir: join(dataDir, 'scratch', sessionId), attachmentsDir: join(dataDir, 'attachments') },
    };
  },
};
const runtime = new RuntimeService({ getHost: () => host, getSidecar: () => sidecar, launch, log: () => {} });
runtime.attachHost(host);
runtime.attachSidecar(sidecar);
const send = frame => process.stdout.write(JSON.stringify({ jsonrpc: '2.0', ...frame }) + '\n');
runtime.onEvent(params => {
  if (['message_start', 'message_update', 'message_end', 'tool_permission_request', 'asktool_request', 'error'].includes(params.event.type)) {
    send({ method: 'agent.event', params });
  }
});
runtime.onTurnEnded(params => send({ method: 'turn.end', params }));

let sessionId, conversation;
async function dispatch(method, params) {
  switch (method) {
    case 'agent.prompt': {
      if (!sessionId || conversation !== params.conversation) {
        const { session } = await host.call('session.create', { mode: 'agent', projectPath: params.projectPath });
        sessionId = session.id;
        conversation = params.conversation;
      }
      // Only the loopback Magpie identifier goes to Pi. Never persist an ACU key.
      provider = { id: params.provider, name: 'ACU', modelId: params.modelId, baseUrl: params.baseUrl,
        apiStyle: 'chat_completions', authKind: 'api_key', apiKey: 'magpie-pi', supportsReasoning: false };
      return runtime.prompt({ sessionId, content: params.content, permissionCeiling: 'ask' });
    }
    case 'agent.abort': return runtime.abort(sessionId);
    case 'permissions.resolve': return host.call(method, params);
    case 'asktool.resolve': return runtime.respondInput({ ...params, sessionId });
    default: throw new Error('Unsupported request');
  }
}
const input = createInterface({ input: process.stdin });
input.on('line', async line => {
  const { id, method, params } = JSON.parse(line);
  try { send({ id, result: await dispatch(method, params) ?? {} }); }
  catch { send({ id, error: { code: -32000, message: 'PI-Desktop request failed' } }); }
});
async function close() {
  await runtime.dispose();
  await sidecar.dispose();
  await host.dispose();
  process.exit();
}
input.once('close', close);
for (const child of [host, sidecar]) child.onExit(({ intentional }) => { if (!intentional) process.exit(1); });
send({ method: 'sidecar.health', params: { ok: true } });
