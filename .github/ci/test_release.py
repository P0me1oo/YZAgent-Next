import base64
import copy
import importlib.util
import io
import json
from pathlib import Path
import subprocess
import tarfile
import tempfile
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location('release', Path(__file__).with_name('release.py'))
release = importlib.util.module_from_spec(spec)
spec.loader.exec_module(release)
SHA = 'a' * 40
VERSION = 'v1.0.0'


def generate_ed25519_keypair(directory: Path, name: str):
    key_path = directory / f'{name}.key'
    subprocess.check_output(['openssl', 'genpkey', '-algorithm', 'ED25519', '-out', str(key_path)])
    pub_pem = subprocess.check_output(['openssl', 'pkey', '-in', str(key_path), '-pubout'], text=True).strip()
    return key_path.read_text(encoding='utf-8'), pub_pem


class ReleaseTests(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory(prefix='ci-release-test-')
        self.addCleanup(self.directory.cleanup)
        self.root = Path(self.directory.name)
        (self.root / '.github/ci').mkdir(parents=True)
        (self.root / 'internal/agentcli').mkdir(parents=True)
        (self.root / 'install.sh').write_text('#!/bin/sh\nRELEASE_PUBLIC_KEY_PEM=""\n')
        (self.root / 'internal/agentcli/release_signature.go').write_text('package agentcli\nvar releasePublicKeyPEM = ""\n')
        self.priv_pem, self.pub_pem = generate_ed25519_keypair(self.root, 'signing')

    def fixtures(self, product, embedded_pub_b64=None):
        (self.root / '.github/ci/checks.json').write_text(json.dumps({'product': product}))
        pub_marker = embedded_pub_b64 if embedded_pub_b64 is not None else base64.b64encode(self.pub_pem.encode('utf-8'))
        for arch in ['amd64', 'arm64']:
            folder = self.root / f'release-{arch}'
            folder.mkdir()
            info = '\n'.join([f'vcs.revision={SHA}', 'vcs.modified=false', 'GOOS=linux', f'GOARCH={arch}', 'CGO_ENABLED=0'])
            if product == 'panel':
                files = {'buildinfo.txt': info.encode(), 'yznext': b'binary', 'web/dist/index.html': b'frontend'}
                manifest = {'commit': SHA, 'version': VERSION, 'platform': f'linux/{arch}', 'files': {name: release.digest(data) for name, data in files.items()}}
                files['release.json'] = json.dumps(manifest).encode()
                with tarfile.open(folder / f'yzboard-next-{VERSION}-linux-{arch}.tar.gz', 'w:gz') as archive:
                    for name, data in files.items():
                        member = tarfile.TarInfo('./' + name)
                        member.size = len(data)
                        archive.addfile(member, io.BytesIO(data))
            else:
                for name in ['yz-agent', 'xboard-node', 'xbctl']:
                    (folder / f'{name}-linux-{arch}').write_bytes(b'binary-' + pub_marker)
                for name in ['yz-agent', 'xbctl']:
                    (folder / f'{name}-linux-{arch}.buildinfo.txt').write_text(info)
            receipt = {'schema': 1, 'kind': 'build', 'id': arch, 'source_sha': SHA, 'version': VERSION,
                       'files': {p.name: release.digest(p.read_bytes()) for p in folder.iterdir()}}
            (folder / 'receipt.json').write_text(json.dumps(receipt))

    def prepare(self, signing_key=None):
        real_run = subprocess.run

        def run_or_mock_git(cmd, *args, **kwargs):
            if cmd and cmd[0] == 'git':
                return subprocess.CompletedProcess(cmd, 0)
            return real_run(cmd, *args, **kwargs)

        with patch.object(release.subprocess, 'run', side_effect=run_or_mock_git):
            release.prepare(self.root, self.root, SHA, VERSION, signing_key=self.priv_pem if signing_key is None else signing_key)

    def test_panel_packages_are_verified_and_checksums_are_generated(self):
        self.fixtures('panel')
        self.prepare(signing_key='')
        sums = (self.root / 'release/SHA256SUMS').read_text()
        self.assertIn('linux-amd64.tar.gz', sums)
        self.assertIn('linux-arm64.tar.gz', sums)
        self.assertIn('build-verification.json', sums)
        self.assertFalse((self.root / 'release/SHA256SUMS.sig').exists())

    def test_agent_release_auto_injects_public_key_into_released_installer_and_signs(self):
        self.fixtures('agent')
        self.prepare()
        # Working tree install.sh remains untouched, while released install.sh has derived public key injected
        self.assertIn('RELEASE_PUBLIC_KEY_PEM=""', (self.root / 'install.sh').read_text())
        released_install = (self.root / 'release/install.sh').read_text()
        self.assertIn(self.pub_pem, released_install)
        sums = (self.root / 'release/SHA256SUMS').read_text()
        self.assertIn(f"{release.digest(released_install.encode('utf-8'))}  install.sh\n", sums)
        self.assertTrue((self.root / 'release/yz-agent-linux-arm64.buildinfo.txt').is_file())
        self.assertTrue((self.root / 'release/SHA256SUMS.sig').is_file())
        raw_sig = base64.b64decode((self.root / 'release/SHA256SUMS.sig').read_text().strip())
        self.assertEqual(len(raw_sig), 64)
        self.assertEqual(len(list((self.root / 'release').iterdir())), 14)

    def test_agent_release_rejects_missing_mismatched_key_or_uninjected_binary(self):
        self.fixtures('agent')
        other_priv, _ = generate_ed25519_keypair(self.root, 'other')
        for bad_key in ['', other_priv]:
            with self.assertRaises(AssertionError):
                self.prepare(signing_key=bad_key)
            for item in (self.root / 'release').iterdir():
                item.unlink()
            (self.root / 'release').rmdir()
        for folder in ['release-amd64', 'release-arm64']:
            for item in (self.root / folder).iterdir():
                item.unlink()
            (self.root / folder).rmdir()
        self.fixtures('agent', embedded_pub_b64=b'uninjected')
        with self.assertRaises(AssertionError):
            self.prepare()

    def test_another_commit_or_version_is_rejected(self):
        self.fixtures('agent')
        path = self.root / 'release-amd64/receipt.json'
        original = json.loads(path.read_text())
        for key, value in [('source_sha', 'b' * 40), ('version', 'v1.0.1'), ('id', 'arm64')]:
            receipt = copy.deepcopy(original)
            receipt[key] = value
            path.write_text(json.dumps(receipt))
            with self.assertRaises(AssertionError):
                self.prepare()
            (self.root / 'release').rmdir()

    def test_changed_or_extra_payload_is_rejected(self):
        self.fixtures('agent')
        (self.root / 'release-amd64/yz-agent-linux-amd64').write_bytes(b'changed')
        with self.assertRaises(AssertionError):
            self.prepare()


if __name__ == '__main__':
    unittest.main()
