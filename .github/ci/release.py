from pathlib import Path
import base64
import hashlib
import json
import os
import re
import shutil
import subprocess
import tarfile
import tempfile


def digest(data):
    return hashlib.sha256(data).hexdigest()


ED25519_SPKI_PREFIX = bytes.fromhex('302a300506032b6570032100')


def assert_ed25519_public_pem(pem_text, message):
    der = subprocess.check_output(
        ['openssl', 'pkey', '-pubin', '-outform', 'DER'],
        input=pem_text.strip().encode('utf-8') + b'\n',
    )
    assert len(der) == 44 and der.startswith(ED25519_SPKI_PREFIX), message


def normalize_public_key_pem(raw_text):
    trimmed = (raw_text or '').strip()
    if not trimmed:
        return ''
    if not trimmed.startswith('-----BEGIN '):
        decoded = base64.b64decode(trimmed).decode('utf-8').strip()
        if decoded.startswith('-----BEGIN '):
            trimmed = decoded
    assert_ed25519_public_pem(trimmed, 'embedded release public key must be Ed25519 PKIX PEM')
    return trimmed


def extract_public_keys(root):
    keys = {}
    install_sh = root / 'install.sh'
    if install_sh.is_file():
        m = re.search(r'^RELEASE_PUBLIC_KEY_PEM="([^"]*)"', install_sh.read_text(encoding='utf-8'), re.M)
        if m and m.group(1).strip():
            keys['install.sh'] = normalize_public_key_pem(m.group(1))
    sig_go = root / 'internal/agentcli/release_signature.go'
    if sig_go.is_file():
        m = re.search(r'var releasePublicKeyPEM = (?:"([^"]*)"|`([^`]*)`)', sig_go.read_text(encoding='utf-8'))
        raw = (m.group(1) if m and m.group(1) is not None else (m.group(2) if m else '')).strip()
        if raw:
            keys['release_signature.go'] = normalize_public_key_pem(raw)
    values = list(keys.values())
    if len(values) > 1:
        assert all(v == values[0] for v in values[1:]), 'embedded release public keys differ between install.sh and release_signature.go'
    return values[0] if values else ''


def inject_install_public_key(install_sh_path, pem_text):
    pem_clean = pem_text.strip()
    assert_ed25519_public_pem(pem_clean, 'public key must be Ed25519 PKIX PEM')
    text = install_sh_path.read_text(encoding='utf-8')
    updated, count = re.subn(
        r'^RELEASE_PUBLIC_KEY_PEM="[^"]*"',
        f'RELEASE_PUBLIC_KEY_PEM="{pem_clean}"',
        text,
        count=1,
        flags=re.M,
    )
    assert count == 1, 'RELEASE_PUBLIC_KEY_PEM placeholder not found in install.sh'
    install_sh_path.write_text(updated, encoding='utf-8')


def derive_and_sign_checksums(signing_key_pem, checksums_path, signature_path, expected_public_key='', install_sh_path=None, agent_binaries=()):
    key_text = (signing_key_pem or '').strip()
    assert key_text, 'missing RELEASE_SIGNING_KEY for agent release'
    with tempfile.TemporaryDirectory(prefix='yz-release-sign-') as tmp:
        tmp_dir = Path(tmp)
        key_file = tmp_dir / 'signing.key'
        sig_bin = tmp_dir / 'SHA256SUMS.sig.bin'
        pub_file = tmp_dir / 'derived.pub'
        key_file.write_text(key_text + '\n', encoding='utf-8')
        os.chmod(key_file, 0o600)
        derived_pub = subprocess.check_output(['openssl', 'pkey', '-in', str(key_file), '-pubout'], text=True).strip()
        assert_ed25519_public_pem(derived_pub, 'RELEASE_SIGNING_KEY must be an Ed25519 private key')
        if expected_public_key:
            assert derived_pub == expected_public_key.strip(), 'RELEASE_SIGNING_KEY does not match embedded public key'
        pub_b64 = base64.b64encode(derived_pub.encode('utf-8'))
        pub_raw = derived_pub.encode('utf-8')
        for binary_path in agent_binaries:
            data = binary_path.read_bytes()
            assert pub_b64 in data or pub_raw in data, f'{binary_path.name} missing embedded release public key'
        if install_sh_path is not None:
            inject_install_public_key(install_sh_path, derived_pub)
        checksums_dir = checksums_path.parent
        checksums_path.write_text(''.join(
            f'{digest(p.read_bytes())}  {p.name}\n'
            for p in sorted(checksums_dir.iterdir())
            if p.is_file() and p.name not in {'SHA256SUMS', 'SHA256SUMS.sig'}
        ))
        pub_file.write_text(derived_pub + '\n', encoding='utf-8')
        subprocess.check_output([
            'openssl', 'pkeyutl', '-sign', '-inkey', str(key_file),
            '-rawin', '-in', str(checksums_path), '-out', str(sig_bin),
        ])
        raw_sig = sig_bin.read_bytes()
        assert len(raw_sig) == 64, 'unexpected Ed25519 signature length'
        subprocess.check_output([
            'openssl', 'pkeyutl', '-verify', '-pubin', '-inkey', str(pub_file),
            '-rawin', '-in', str(checksums_path), '-sigfile', str(sig_bin),
        ])
        signature_path.write_text(base64.b64encode(raw_sig).decode('ascii') + '\n', encoding='utf-8')


def prepare(root, temporary, source, version, signing_key=None):
    config = json.loads((root / '.github/ci/checks.json').read_text())
    product = config['product']
    output = temporary / 'release'
    output.mkdir()
    receipts = []
    for arch in ['amd64', 'arm64']:
        directory = temporary / f'release-{arch}'
        receipt = json.loads((directory / 'receipt.json').read_text())
        assert receipt['schema'] == 1 and receipt['kind'] == 'build' and receipt['id'] == arch
        assert receipt['source_sha'] == source and receipt['version'] == version
        files = {str(p.relative_to(directory)): digest(p.read_bytes()) for p in directory.rglob('*') if p.is_file() and p.name != 'receipt.json'}
        assert files == receipt['files'], 'artifact checksum mismatch'
        if product == 'panel':
            name = f'yzboard-next-{version}-linux-{arch}.tar.gz'
            assert set(files) == {name}, 'unexpected panel artifact'
            with tarfile.open(directory / name) as archive:
                members = {member.name.removeprefix('./'): member for member in archive if member.isfile()}
                read = lambda name: archive.extractfile(members[name]).read()
                manifest = json.loads(read('release.json'))
                assert manifest['commit'] == source and manifest['version'] == version
                assert manifest['platform'] == f'linux/{arch}'
                for file, checksum in manifest['files'].items():
                    assert digest(read(file)) == checksum, file
                info = read('buildinfo.txt').decode()
                for marker in [f'vcs.revision={source}', 'vcs.modified=false', f'GOARCH={arch}', 'GOOS=linux', 'CGO_ENABLED=0']:
                    assert marker in info, marker
            shutil.copy2(directory / name, output / name)
        else:
            expected = {f'{name}-linux-{arch}' for name in ['yz-agent', 'xboard-node', 'xbctl']}
            expected |= {f'{name}-linux-{arch}.buildinfo.txt' for name in ['yz-agent', 'xbctl']}
            assert set(files) == expected, 'unexpected Agent artifact'
            for name in ['yz-agent', 'xbctl']:
                info = (directory / f'{name}-linux-{arch}.buildinfo.txt').read_text()
                for marker in [f'vcs.revision={source}', 'vcs.modified=false', f'GOARCH={arch}', 'GOOS=linux', 'CGO_ENABLED=0']:
                    assert marker in info, marker
            assert files[f'yz-agent-linux-{arch}'] == files[f'xboard-node-linux-{arch}']
            for name in expected:
                shutil.copy2(directory / name, output / name)
        receipts.append(receipt)
    shutil.copy2(root / 'install.sh', output / 'install.sh')
    if product == 'panel':
        with (output / f'yzboard-next-{version}-source.tar.gz').open('wb') as target:
            subprocess.run(['git', 'archive', '--format=tar.gz', f'--prefix=yzboard-next-{version}/', source], cwd=root, stdout=target, check=True)
    (output / 'build-verification.json').write_text(json.dumps(receipts, indent=2) + '\n')
    checksums_path = output / 'SHA256SUMS'
    if product == 'agent':
        resolved_key = signing_key if signing_key is not None else os.environ.get('RELEASE_SIGNING_KEY', '')
        agent_binaries = [output / f'yz-agent-linux-{arch}' for arch in ['amd64', 'arm64']]
        derive_and_sign_checksums(
            resolved_key,
            checksums_path,
            output / 'SHA256SUMS.sig',
            extract_public_keys(root),
            install_sh_path=output / 'install.sh',
            agent_binaries=agent_binaries,
        )
    else:
        checksums_path.write_text(''.join(f'{digest(p.read_bytes())}  {p.name}\n' for p in sorted(output.iterdir()) if p.is_file()))


if __name__ == '__main__':
    root = Path.cwd()
    source, version = os.environ['SOURCE_SHA'], os.environ['BUILD_VERSION']
    temporary = Path(os.environ['RUNNER_TEMP'])
    prepare(root, temporary, source, version)
