const { test } = require('node:test');
const assert = require('node:assert/strict');
const { generateKeyPairSync } = require('node:crypto');
const { mkdtempSync, writeFileSync, readFileSync, rmSync, mkdirSync, cpSync } = require('node:fs');
const { execFileSync, spawn } = require('node:child_process');
const { createServer } = require('node:http');
const { tmpdir } = require('node:os');
const { join } = require('node:path');
const { fingerprint, version, trustedRun, findReusable, verifyReceipt, payloadFiles, verifyPayload, deriveReleasePublicKey } = require('./pipeline.cjs');

const source = 'a'.repeat(40), otherSource = 'b'.repeat(40);
const entry = { id: 'backend', kind: 'check', artifact: 'ci-backend-expected', job: 'Check (backend)', source_sha: source };
const run = { id: 10, path: '.github/workflows/ci.yml', head_sha: source, head_repository: { full_name: 'owner/repo' }, event: 'push', head_branch: 'main' };
const artifact = { id: 100, name: entry.artifact, expired: false, expires_at: '2100-01-01T00:00:00Z', workflow_run: { id: 10, head_sha: source } };
const job = { name: entry.job, status: 'completed', conclusion: 'success' };

function apiFor(artifacts = [artifact], candidate = run, candidateJob = job) {
  return async url => {
    if (url.startsWith('/actions/artifacts?')) return { artifacts };
    if (url.includes('/jobs?')) return { jobs: [candidateJob] };
    if (url === '/actions/runs/10') return candidate;
    throw new Error('Unexpected API call: ' + url);
  };
}

test('frontend changes keep backend evidence; shared workflow and dependency changes invalidate it', () => {
  const files = [{ path: 'backend/go.mod', object: 'module' }, { path: 'backend/app.go', object: 'code' },
    { path: 'frontend/App.vue', object: 'ui' }, { path: '.github/workflows/ci.yml', object: 'workflow' }, { path: 'README.md', object: 'docs' }];
  const base = fingerprint(files, ['backend/'], 'ubuntu24:image1');
  const changed = (name, object) => files.map(file => file.path === name ? { ...file, object } : file);
  assert.equal(base, fingerprint(changed('frontend/App.vue', 'new-ui'), ['backend/'], 'ubuntu24:image1'));
  assert.equal(base, fingerprint(changed('README.md', 'new-docs'), ['backend/'], 'ubuntu24:image1'));
  for (const name of ['backend/app.go', 'backend/go.mod', '.github/workflows/ci.yml']) {
    assert.notEqual(base, fingerprint(changed(name, 'new'), ['backend/'], 'ubuntu24:image1'));
  }
  assert.notEqual(base, fingerprint(files, ['backend/'], 'ubuntu24:image2'));
});

test('build fingerprints bind commit, version and architecture', () => {
  const files = [{ path: 'source', object: 'code' }];
  const options = { source, version: 'v1.0.0', arch: 'amd64' };
  const base = fingerprint(files, ['source'], 'image', options);
  for (const extra of [{ source: otherSource }, { version: 'v1.0.1' }, { arch: 'arm64' }]) {
    assert.notEqual(base, fingerprint(files, ['source'], 'image', { ...options, ...extra }));
  }
});

test('release version must match source; development builds cannot be published as stable', () => {
  const config = { version_file: 'version.go', version_pattern: 'Version = "([^"]+)"' };
  assert.equal(version(config, () => 'Version = "0.62.0"', 'v0.62.0'), 'v0.62.0');
  assert.throws(() => version(config, () => 'Version = "0.62.0"', 'v0.63.0'));
  assert.throws(() => version(config, () => 'Version = "0.62.0-dev"', 'v0.62.0'));
  assert.throws(() => version(config, () => 'Version = "0.62.0"', 'main'));
});

test('successful component can be reused even when an unrelated job failed', async () => {
  const results = await findReusable([entry], apiFor([artifact], { ...run, status: 'completed', conclusion: 'failure' }), 'owner/repo', 20);
  assert.equal(results[0].reuse, true);
  assert.equal(results[0].run_id, '10');
});

test('matching check inputs allow reuse across commits, build outputs never do', async () => {
  const candidate = { ...run, head_sha: otherSource };
  const file = { ...artifact, workflow_run: { id: 10, head_sha: otherSource } };
  assert.equal((await findReusable([entry], apiFor([file], candidate), 'owner/repo', 20))[0].reuse, true);
  assert.equal((await findReusable([{ ...entry, kind: 'build' }], apiFor([file], candidate), 'owner/repo', 20))[0].reuse, false);
});

test('failed, skipped and incomplete jobs never provide evidence', async () => {
  for (const state of [{ conclusion: 'failure' }, { conclusion: 'skipped' }, { status: 'in_progress', conclusion: null }]) {
    assert.equal((await findReusable([entry], apiFor([artifact], run, { ...job, ...state }), 'owner/repo', 20))[0].reuse, false);
  }
});

test('PR, fork, other workflow and untrusted branch artifacts are rejected', async () => {
  for (const candidate of [{ ...run, event: 'pull_request' }, { ...run, head_repository: { full_name: 'other/fork' } },
    { ...run, path: '.github/workflows/other.yml' }, { ...run, head_branch: 'feature' }]) {
    assert.equal(trustedRun(candidate, 'owner/repo'), false);
    assert.equal((await findReusable([entry], apiFor([artifact], candidate), 'owner/repo', 20))[0].reuse, false);
  }
});

test('expired, missing and current-run artifacts require execution', async () => {
  for (const files of [[], [{ ...artifact, expired: true }], [{ ...artifact, expires_at: '2000-01-01T00:00:00Z' }],
    [{ ...artifact, workflow_run: { id: 20, head_sha: source } }]]) {
    assert.equal((await findReusable([entry], apiFor(files), 'owner/repo', 20))[0].reuse, false);
  }
});

test('receipt and payload verification reject wrong inputs, source, version, release key or altered files', () => {
  const expected = { schema: 1, id: 'amd64', fingerprint: 'hash', environment: 'image', kind: 'build', source_sha: source, version: 'v1.0.0', release_public_key: 'k1' };
  verifyReceipt(expected, expected);
  for (const change of [{ source_sha: otherSource }, { version: 'v1.0.1' }, { fingerprint: 'other' }, { environment: 'other' }, { release_public_key: 'k2' }]) {
    assert.throws(() => verifyReceipt({ ...expected, ...change }, expected));
  }
  const directory = mkdtempSync(join(tmpdir(), 'ci-payload-test-'));
  try {
    writeFileSync(join(directory, 'binary'), 'verified artifact');
    const receipt = { files: payloadFiles(directory) };
    verifyPayload(receipt, directory);
    writeFileSync(join(directory, 'binary'), 'modified artifact');
    assert.throws(() => verifyPayload(receipt, directory));
  } finally { rmSync(directory, { recursive: true }); }
});

test('deriveReleasePublicKey derives Ed25519 public key and rejects non-Ed25519 or mismatched keys', () => {
  const ed = generateKeyPairSync('ed25519');
  const privPem = ed.privateKey.export({ type: 'pkcs8', format: 'pem' }).toString();
  const pubPem = ed.publicKey.export({ type: 'spki', format: 'pem' }).toString().trim();
  assert.equal(deriveReleasePublicKey(privPem), pubPem);
  assert.equal(deriveReleasePublicKey('', pubPem), pubPem);
  const other = generateKeyPairSync('ed25519').publicKey.export({ type: 'spki', format: 'pem' }).toString();
  assert.throws(() => deriveReleasePublicKey(privPem, other));
  const rsa = generateKeyPairSync('rsa', { modulusLength: 2048 }).privateKey.export({ type: 'pkcs8', format: 'pem' }).toString();
  assert.throws(() => deriveReleasePublicKey(rsa));
});

test('agent plan binds build fingerprint to RELEASE_SIGNING_KEY and requires it on release tag', async () => {
  const directory = mkdtempSync(join(tmpdir(), 'ci-agent-plan-test-'));
  const execute = (...args) => execFileSync('git', args, { cwd: directory, stdio: 'pipe', encoding: 'utf8' }).trim();
  const server = createServer((req, res) => {
    res.setHeader('Content-Type', 'application/json');
    res.end(JSON.stringify({ artifacts: [] }));
  });
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  try {
    cpSync(__dirname, join(directory, '.github/ci'), { recursive: true, filter: p => !p.includes('__pycache__') });
    writeFileSync(join(directory, '.github/ci/checks.json'), JSON.stringify({
      product: 'agent', version_file: 'Makefile', version_pattern: '^VERSION \\?= (v[^\\s]+)',
      build_inputs: ['Makefile', 'install.sh'], checks: [{ id: 'installer', inputs: ['install.sh'] }],
    }));
    mkdirSync(join(directory, '.github/workflows'));
    writeFileSync(join(directory, '.github/workflows/ci.yml'), 'name: agent\n');
    writeFileSync(join(directory, 'Makefile'), 'VERSION ?= v4.0.0\n');
    writeFileSync(join(directory, 'install.sh'), '#!/bin/sh\nRELEASE_PUBLIC_KEY_PEM=""\n');
    execute('init', '-q');
    execute('config', 'user.name', 'CI Test');
    execute('config', 'user.email', 'ci-test@example.invalid');
    execute('add', '.');
    execute('commit', '-qm', 'agent fixture');
    execute('tag', 'v4.0.0');

    const runPlan = async (signingKey, tag = '') => {
      const outPath = join(directory, 'output');
      writeFileSync(outPath, '');
      const child = spawn(process.execPath, ['.github/ci/pipeline.cjs', 'plan'], {
        cwd: directory,
        env: {
          ...process.env, GITHUB_API_URL: `http://127.0.0.1:${server.address().port}`, GITHUB_REPOSITORY: 'owner/repo',
          GITHUB_RUN_ID: '1', GITHUB_SHA: execute('rev-parse', 'HEAD'), GITHUB_OUTPUT: outPath,
          GITHUB_STEP_SUMMARY: join(directory, 'summary'), GITHUB_TOKEN: '', RELEASE_TAG: tag, FORCE_CHECKS: 'false',
          RELEASE_SIGNING_KEY: signingKey, ImageOS: 'ubuntu24', ImageVersion: 'fixture-image',
        },
        stdio: ['ignore', 'pipe', 'pipe'],
      });
      const code = await new Promise(resolve => child.on('close', resolve));
      return { code, out: readFileSync(outPath, 'utf8') };
    };

    const withoutKeyBranch = await runPlan('', '');
    assert.equal(withoutKeyBranch.code, 0);
    assert.match(withoutKeyBranch.out, /^release_public_key=$/m);

    const withoutKeyTag = await runPlan('', 'v4.0.0');
    assert.notEqual(withoutKeyTag.code, 0);

    const ed = generateKeyPairSync('ed25519');
    const privPem = ed.privateKey.export({ type: 'pkcs8', format: 'pem' }).toString();
    const pubB64 = Buffer.from(ed.publicKey.export({ type: 'spki', format: 'pem' }).toString().trim(), 'utf8').toString('base64');
    const withKeyTag = await runPlan(privPem, 'v4.0.0');
    assert.equal(withKeyTag.code, 0);
    assert.ok(withKeyTag.out.includes(`release_public_key=${pubB64}\n`));
    const parseArtifact = text => text.match(/^build_amd64_artifact=(.+)$/m)[1];
    assert.notEqual(parseArtifact(withoutKeyBranch.out), parseArtifact(withKeyTag.out));
  } finally {
    await new Promise(resolve => server.close(resolve));
    rmSync(directory, { recursive: true });
  }
});

test('branch validation, tag promotion and frontend-only changes produce the correct execution plan', async () => {
  const directory = mkdtempSync(join(tmpdir(), 'ci-plan-test-'));
  const execute = (...args) => execFileSync('git', args, { cwd: directory, stdio: 'pipe', encoding: 'utf8' }).trim();
  let artifacts = [], runs = new Map(), jobs = new Map();
  const server = createServer((request, response) => {
    const url = request.url;
    const id = Number(url.match(/\/runs\/(\d+)/)?.[1]);
    response.setHeader('Content-Type', 'application/json');
    response.end(JSON.stringify(url.includes('/artifacts?') ? { artifacts } : url.includes('/jobs?') ? { jobs: jobs.get(id) } : runs.get(id)));
  });
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  try {
    cpSync(__dirname, join(directory, '.github/ci'), { recursive: true, filter: path => !path.includes('__pycache__') });
    const config = { product: 'panel', version_file: 'backend/version', version_pattern: '^(v[^\\s]+)$',
      build_inputs: ['backend/', 'frontend/'], checks: [
        { id: 'backend', inputs: ['backend/'] }, { id: 'frontend-build', inputs: ['frontend/'] },
        { id: 'installation', inputs: ['backend/', 'frontend/'] },
      ] };
    writeFileSync(join(directory, '.github/ci/checks.json'), JSON.stringify(config));
    mkdirSync(join(directory, '.github/workflows'));
    writeFileSync(join(directory, '.github/workflows/ci.yml'), 'name: fixture\n');
    mkdirSync(join(directory, 'backend'));
    mkdirSync(join(directory, 'frontend'));
    writeFileSync(join(directory, 'backend/version'), 'v1.0.0');
    writeFileSync(join(directory, 'frontend/app'), 'initial');
    execute('init', '-q');
    execute('config', 'user.name', 'CI Test');
    execute('config', 'user.email', 'ci-test@example.invalid');
    execute('add', '.');
    execute('commit', '-qm', 'fixture');
    const commit = execute('rev-parse', 'HEAD');
    const plan = async (id, tag = '') => {
      const output = join(directory, 'output');
      writeFileSync(output, '');
      const child = spawn(process.execPath, ['.github/ci/pipeline.cjs', 'plan'], { cwd: directory, env: {
        ...process.env, GITHUB_API_URL: `http://127.0.0.1:${server.address().port}`, GITHUB_REPOSITORY: 'owner/repo',
        GITHUB_RUN_ID: String(id), GITHUB_SHA: execute('rev-parse', 'HEAD'), GITHUB_OUTPUT: output,
        GITHUB_STEP_SUMMARY: join(directory, 'summary'), GITHUB_TOKEN: '', RELEASE_TAG: tag, FORCE_CHECKS: 'false',
        ImageOS: 'ubuntu24', ImageVersion: 'fixture-image',
      }, stdio: ['ignore', 'pipe', 'pipe'] });
      let error = '';
      child.stderr.on('data', value => { error += value; });
      const code = await new Promise(resolve => child.on('close', resolve));
      assert.equal(code, 0, error);
      return Object.fromEntries(readFileSync(output, 'utf8').trim().split('\n').map(line => {
        const at = line.indexOf('=');
        const key = line.slice(0, at), value = line.slice(at + 1);
        return [key, ['checks', 'installation', 'builds'].includes(key) ? JSON.parse(value).include : value];
      }));
    };
    const first = await plan(10);
    const entries = [...first.checks, ...first.installation, ...first.builds];
    assert.ok(entries.every(entry => !entry.reuse));
    artifacts = entries.map((entry, i) => ({ ...artifact, id: 100 + i, name: entry.artifact, workflow_run: { id: 10, head_sha: commit } }));
    runs.set(10, { ...run, head_sha: commit });
    jobs.set(10, entries.map(entry => ({ ...job, name: entry.job })));
    execute('tag', 'v1.0.0');
    const tag = await plan(11, 'v1.0.0');
    assert.ok([...tag.checks, ...tag.installation, ...tag.builds].every(entry => entry.reuse));
    assert.equal(tag.frontend_run_id, '10');
    writeFileSync(join(directory, 'frontend/app'), 'updated');
    execute('add', 'frontend/app');
    execute('commit', '-qm', 'frontend update');
    const changed = await plan(12);
    assert.equal(changed.checks.find(entry => entry.id === 'backend').reuse, true);
    assert.equal(changed.checks.find(entry => entry.id === 'frontend-build').reuse, false);
    assert.equal(changed.installation[0].reuse, false);
    assert.ok(changed.builds.every(entry => !entry.reuse));
  } finally {
    await new Promise(resolve => server.close(resolve));
    rmSync(directory, { recursive: true });
  }
});
