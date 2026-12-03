const assert = require('node:assert/strict');
const { execFileSync } = require('node:child_process');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const test = require('node:test');

const script = path.resolve(__dirname, '../scripts/workbuddy-install-smoke.sh').replaceAll(path.sep, '/');

test('release uses the last published tree to scope the WorkBuddy install test', t => {
  const cwd = fs.mkdtempSync(path.join(os.tmpdir(), 'workbuddy-smoke-'));
  t.after(() => fs.rmSync(cwd, { force: true, recursive: true }));
  const git = (...args) => execFileSync('git', args, { cwd, encoding: 'utf8' }).trim();
  const commit = file => {
    fs.mkdirSync(path.dirname(path.join(cwd, file)), { recursive: true });
    fs.writeFileSync(path.join(cwd, file), 'fixture\n');
    git('add', '--', file);
    git('-c', 'user.name=Fixture', '-c', 'user.email=fixture@example.invalid', '-c', 'commit.gpgsign=false', 'commit', '-qm', file);
  };
  const smoke = (base, head = 'HEAD') => execFileSync('bash', [script, base, head], { cwd, encoding: 'utf8' }).trim();

  git('init', '-q');
  commit('README.md');
  const released = git('rev-parse', 'HEAD');
  commit('web/app.js');
  commit('kernel_install.go');
  assert.equal(smoke(released), 'false');
  const uiOnly = git('rev-parse', 'HEAD');
  commit('workbuddy_reenable.go');
  const workbuddy = git('rev-parse', 'HEAD');
  commit('web/styles.css');
  assert.equal(smoke(uiOnly), 'true', 'the preceding commit alone is not the release baseline');
  assert.equal(smoke(workbuddy), 'false');
  commit('cmd/setup/main_windows.go');
  assert.equal(smoke(workbuddy), 'true');
  assert.equal(smoke('missing-release'), 'true');
});
