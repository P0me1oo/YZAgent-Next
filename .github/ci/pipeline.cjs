const { createHash, createPrivateKey, createPublicKey } = require('node:crypto');
const { execFileSync } = require('node:child_process');
const { existsSync, readFileSync, writeFileSync, appendFileSync, mkdirSync, readdirSync } = require('node:fs');
const path = require('node:path');

const workflow = '.github/workflows/ci.yml';
const git = (...args) => execFileSync('git', args, { encoding: 'utf8' }).trim();
const sha256 = value => createHash('sha256').update(value).digest('hex');
const matches = (file, pattern) => pattern.endsWith('/') ? file.startsWith(pattern) : file === pattern;
const runtimeEnvironment = () => `${process.env.ImageOS || 'ubuntu24'}:${process.env.ImageVersion || 'unknown'}`;

function normalizePublicKeyPem(value) {
  let trimmed = (value || '').trim();
  if (!trimmed) return '';
  if (!trimmed.startsWith('-----BEGIN ')) {
    const decoded = Buffer.from(trimmed, 'base64').toString('utf8').trim();
    if (decoded.startsWith('-----BEGIN ')) trimmed = decoded;
  }
  const pub = createPublicKey(trimmed);
  if (pub.asymmetricKeyType !== 'ed25519') {
    throw new Error('Embedded release public key must be an Ed25519 key');
  }
  return pub.export({ type: 'spki', format: 'pem' }).toString().trim();
}

function extractEmbeddedReleasePublicKey(rootDir = '.') {
  const found = [];
  const installSh = path.join(rootDir, 'install.sh');
  if (existsSync(installSh)) {
    const match = readFileSync(installSh, 'utf8').match(/^RELEASE_PUBLIC_KEY_PEM="([^"]*)"/m);
    if (match && match[1].trim()) found.push(normalizePublicKeyPem(match[1]));
  }
  const sigGo = path.join(rootDir, 'internal/agentcli/release_signature.go');
  if (existsSync(sigGo)) {
    const match = readFileSync(sigGo, 'utf8').match(/var releasePublicKeyPEM = (?:"([^"]*)"|`([^`]*)`)/);
    const raw = (match?.[1] ?? match?.[2] ?? '').trim();
    if (raw) found.push(normalizePublicKeyPem(raw));
  }
  if (found.length > 1 && found.some(item => item !== found[0])) {
    throw new Error('Embedded release public keys differ between install.sh and release_signature.go');
  }
  return found[0] || '';
}

function deriveReleasePublicKey(signingKeyPem, embeddedPem = '') {
  const normalizedEmbedded = embeddedPem ? normalizePublicKeyPem(embeddedPem) : '';
  const rawKey = (signingKeyPem || '').trim();
  if (!rawKey) return normalizedEmbedded;
  const priv = createPrivateKey(rawKey);
  if (priv.asymmetricKeyType !== 'ed25519') {
    throw new Error('RELEASE_SIGNING_KEY must be an Ed25519 private key');
  }
  const derived = createPublicKey(priv).export({ type: 'spki', format: 'pem' }).toString().trim();
  if (normalizedEmbedded && normalizedEmbedded !== derived) {
    throw new Error('RELEASE_SIGNING_KEY does not match embedded release public key');
  }
  return derived;
}

function fingerprint(files, inputs, environment, extra = {}) {
  const selected = files.filter(file =>
    (file.path.startsWith('.github/ci/') || file.path.startsWith('.github/workflows/') ||
      inputs.some(pattern => matches(file.path, pattern))) && !file.path.endsWith('.md'));
  if (!selected.length) throw new Error('No inputs selected');
  return sha256(JSON.stringify({ schema: 1, environment, extra, files: selected }));
}

function version(config, read, requestedTag) {
  const source = read(config.version_file);
  const match = source.match(new RegExp(config.version_pattern, 'm'));
  if (!match) throw new Error('Cannot read source version');
  const value = 'v' + match[1].replace(/^v/, '');
  if (!/^v\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?$/.test(value)) throw new Error('Invalid source version');
  if (requestedTag && (!/^v(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$/.test(requestedTag) || requestedTag !== value)) {
    throw new Error('Release tag must match the source version');
  }
  return value;
}

function trustedRun(run, repository) {
  return run.path === workflow && run.head_repository?.full_name === repository &&
    ['push', 'workflow_dispatch'].includes(run.event) &&
    (['main', 'master', 'dev'].includes(run.head_branch) || /^v\d+\.\d+\.\d+$/.test(run.head_branch));
}

async function findReusable(entries, api, repository, currentRun, now = Date.now()) {
  const wanted = new Map(entries.map(entry => [entry.artifact, entry]));
  const found = new Map(), runs = new Map(), jobs = new Map();
  // Bounded lookup: an older or unavailable result is a cache miss, never a pass.
  for (let page = 1; page <= 10 && found.size < wanted.size; page++) {
    const response = await api(`/actions/artifacts?per_page=100&page=${page}`);
    for (const artifact of response.artifacts) {
      const entry = wanted.get(artifact.name), runId = artifact.workflow_run?.id;
      const expires = Date.parse(artifact.expires_at);
      if (!entry || found.has(entry.artifact) || !runId || String(runId) === String(currentRun) ||
          artifact.expired || !Number.isFinite(expires) || expires <= now) continue;
      if (!runs.has(runId)) runs.set(runId, await api(`/actions/runs/${runId}`));
      const run = runs.get(runId);
      if (!trustedRun(run, repository) || artifact.workflow_run.head_sha !== run.head_sha ||
          (entry.kind === 'build' && run.head_sha !== entry.source_sha)) continue;
      if (!jobs.has(runId)) {
        const list = [];
        for (let jobPage = 1; ; jobPage++) {
          const result = await api(`/actions/runs/${runId}/jobs?filter=latest&per_page=100&page=${jobPage}`);
          list.push(...result.jobs);
          if (result.jobs.length < 100) break;
        }
        jobs.set(runId, list);
      }
      if (jobs.get(runId).some(job => job.name === entry.job && job.status === 'completed' && job.conclusion === 'success')) {
        found.set(entry.artifact, { reuse: true, run_id: String(runId), artifact_id: String(artifact.id) });
      }
    }
    if (response.artifacts.length < 100) break;
  }
  return entries.map(entry => ({ ...entry, ...(found.get(entry.artifact) || { reuse: false, run_id: String(currentRun), artifact_id: '' }) }));
}

function verifyReceipt(receipt, expected) {
  for (const key of ['schema', 'id', 'fingerprint', 'environment']) {
    if (receipt[key] !== expected[key]) throw new Error(`Receipt mismatch: ${key}`);
  }
  if (expected.kind === 'build' && (receipt.source_sha !== expected.source_sha ||
      receipt.version !== expected.version ||
      (expected.release_public_key || '') !== (receipt.release_public_key || ''))) {
    throw new Error('Build source, version or release public key mismatch');
  }
  if (!/^[a-f0-9]{40}$/.test(receipt.source_sha)) throw new Error('Invalid receipt source');
}

function payloadFiles(directory, prefix = '') {
  const files = {};
  for (const item of readdirSync(path.join(directory, prefix), { withFileTypes: true })) {
    const name = prefix + item.name;
    if (name === 'receipt.json') continue;
    if (item.isDirectory()) Object.assign(files, payloadFiles(directory, name + '/'));
    else if (item.isFile()) files[name] = sha256(readFileSync(path.join(directory, name)));
    else throw new Error('Unexpected artifact entry');
  }
  return files;
}

function verifyPayload(receipt, directory) {
  const actual = payloadFiles(directory);
  if (!receipt.files || Object.keys(actual).length !== Object.keys(receipt.files).length ||
      Object.entries(actual).some(([name, hash]) => receipt.files[name] !== hash)) {
    throw new Error('Artifact payload checksum mismatch');
  }
}

function sources() {
  return execFileSync('git', ['ls-tree', '-rz', '--full-tree', 'HEAD'], { encoding: 'utf8' })
    .split('\0').filter(Boolean).map(line => {
      const [info, file] = line.split('\t');
      return { path: file, object: info };
    });
}

function output(name, value) {
  appendFileSync(process.env.GITHUB_OUTPUT, `${name}=${typeof value === 'string' ? value : JSON.stringify(value)}\n`);
}

async function plan() {
  const config = JSON.parse(readFileSync('.github/ci/checks.json', 'utf8'));
  const source = git('rev-parse', 'HEAD');
  if (source !== process.env.GITHUB_SHA) throw new Error('Checkout does not match event commit');
  const tag = process.env.RELEASE_TAG || '';
  const buildVersion = version(config, file => readFileSync(file, 'utf8'), tag);
  if (tag && git('rev-parse', `refs/tags/${tag}^{commit}`) !== source) throw new Error('Tag points to another commit');
  let releasePublicKey = '';
  if (config.product === 'agent') {
    const pubPem = deriveReleasePublicKey(process.env.RELEASE_SIGNING_KEY || '', extractEmbeddedReleasePublicKey('.'));
    if (tag && !pubPem) throw new Error('Agent release requires RELEASE_SIGNING_KEY');
    releasePublicKey = pubPem ? Buffer.from(pubPem, 'utf8').toString('base64') : '';
  }
  const environment = runtimeEnvironment();
  const files = sources();
  const checks = config.checks.map(check => {
    const hash = fingerprint(files, check.inputs, environment, { id: check.id });
    return { ...check, kind: 'check', schema: 1, fingerprint: hash, environment, source_sha: source,
      version: buildVersion, job: `Check (${check.id})`, artifact: `ci-${check.id}-${hash}` };
  });
  const builds = ['amd64', 'arm64'].map(arch => {
    const extra = config.product === 'agent'
      ? { source, version: buildVersion, arch, release_public_key: releasePublicKey }
      : { source, version: buildVersion, arch };
    const hash = fingerprint(files, config.build_inputs, environment, extra);
    const entry = { id: arch, arch, kind: 'build', schema: 1, fingerprint: hash, environment, source_sha: source,
      version: buildVersion, job: `Build (${arch})`, artifact: `ci-build-${arch}-${hash}` };
    if (config.product === 'agent') entry.release_public_key = releasePublicKey;
    return entry;
  });
  const api = async suffix => {
    const response = await fetch(`${process.env.GITHUB_API_URL}/repos/${process.env.GITHUB_REPOSITORY}${suffix}`, {
      headers: { Authorization: `Bearer ${process.env.GITHUB_TOKEN}`, Accept: 'application/vnd.github+json', 'X-GitHub-Api-Version': '2022-11-28' },
      signal: AbortSignal.timeout(30000),
    });
    if (!response.ok) throw new Error(`Actions API returned ${response.status}`);
    return response.json();
  };
  let entries = [...checks, ...builds].map(entry => ({ ...entry, reuse: false, run_id: process.env.GITHUB_RUN_ID, artifact_id: '' }));
  if (process.env.FORCE_CHECKS !== 'true') {
    try { entries = await findReusable(entries, api, process.env.GITHUB_REPOSITORY, process.env.GITHUB_RUN_ID); }
    catch (error) { console.log(`Reuse unavailable; all required jobs will run: ${error.message}`); }
  }
  const checkEntries = entries.filter(entry => entry.kind === 'check');
  const buildEntries = entries.filter(entry => entry.kind === 'build');
  output('checks', { include: checkEntries.filter(entry => entry.id !== 'installation') });
  output('installation', { include: checkEntries.filter(entry => entry.id === 'installation') });
  output('builds', { include: buildEntries });
  output('source_sha', source);
  output('version', buildVersion);
  output('release_tag', tag);
  output('release_public_key', releasePublicKey);
  const frontend = checkEntries.find(check => check.id === 'frontend-build');
  if (frontend) {
    output('frontend_artifact', frontend.artifact);
    output('frontend_run_id', frontend.run_id);
    output('frontend_entry', frontend);
  }
  for (const entry of buildEntries) {
    output(`build_${entry.arch}_artifact`, entry.artifact);
    output(`build_${entry.arch}_run_id`, entry.run_id);
  }
  appendFileSync(process.env.GITHUB_STEP_SUMMARY, `## 检查与构建\n\n| 项目 | 处理 | 来源 |\n| --- | --- | --- |\n` +
    entries.map(entry => `| ${entry.id} | ${entry.reuse ? '复用成功结果' : '执行'} | ${entry.run_id} |`).join('\n') + '\n');
}

if (require.main === module) {
  (async () => {
    const command = process.argv[2];
    if (command === 'plan') return plan();
    const expected = JSON.parse(process.env.CI_ENTRY);
    const directory = process.env.CI_RESULT_DIRECTORY || path.join(process.env.RUNNER_TEMP, 'ci-result');
    if (runtimeEnvironment() !== expected.environment) throw new Error('Runner image changed; start a fresh workflow plan');
    if (command === 'record') {
      if (git('rev-parse', 'HEAD') !== expected.source_sha) throw new Error('Source changed during job');
      execFileSync('git', ['diff', '--exit-code', 'HEAD', '--'], { stdio: 'pipe' });
      mkdirSync(directory, { recursive: true });
      expected.files = payloadFiles(directory);
      writeFileSync(path.join(directory, 'receipt.json'), JSON.stringify(expected, null, 2) + '\n');
    } else if (command === 'verify') {
      const receipt = JSON.parse(readFileSync(path.join(directory, 'receipt.json'), 'utf8'));
      verifyReceipt(receipt, expected);
      verifyPayload(receipt, directory);
    } else throw new Error('Unknown pipeline command');
  })().catch(error => { console.error(error.message); process.exitCode = 1; });
}

module.exports = { fingerprint, version, trustedRun, findReusable, verifyReceipt, payloadFiles, verifyPayload, deriveReleasePublicKey };
