"""Generate local, unapproved release candidates; never publish them."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile


TOOL = 'github.com/CycloneDX/cyclonedx-gomod/cmd/cyclonedx-gomod@v1.12.0'
FORBIDDEN = re.compile(
    r'\b[A-Za-z]:[\\/]|/(?:Users|home)/|file://|'
    r'-----BEGIN (?:RSA |EC |OPENSSH )?PRIVATE KEY-----|'
    r'\bgh[pousr]_[A-Za-z0-9]{20,}|\bAKIA[A-Z0-9]{16}\b'
)


def private_value(value):
    if isinstance(value, dict):
        return any(private_value(item) for item in value.values())
    if isinstance(value, list):
        return any(private_value(item) for item in value)
    return isinstance(value, str) and (
        FORBIDDEN.search(value) or value.startswith(('/', '\\\\'))
        or re.search(r'https?://[^/\s]*@', value)
    )


def validate_bom(bom):
    if (bom.get('bomFormat') != 'CycloneDX' or bom.get('specVersion') != '1.6'
            or not isinstance(bom.get('metadata', {}).get('component'), dict)
            or not isinstance(bom.get('components'), list)):
        raise ValueError('Invalid CycloneDX document')
    if private_value(bom):
        raise ValueError('Confidential or local information in generated metadata')
    seen = set()
    for component in bom['components']:
        identity = (component.get('group', ''), component.get('name'), component.get('version'))
        if not identity[1] or not identity[2] or identity in seen:
            raise ValueError('Invalid or duplicate dependency identity')
        seen.add(identity)


def license_inventory(bom):
    validate_bom(bom)
    result = []
    for component in bom['components']:
        detected = set()
        for item in component.get('evidence', {}).get('licenses', []):
            license_info = item.get('license', {})
            value = license_info.get('id') or license_info.get('name') or item.get('expression')
            if value:
                detected.add(value)
        result.append({
            'module': '/'.join(filter(None, [component.get('group'), component['name']])),
            'version': component['version'],
            'purl': component.get('purl'),
            'detected_licenses': sorted(detected) or ['NOASSERTION'],
            'license_concluded': 'NOASSERTION',
        })
    return sorted(result, key=lambda row: (row['module'], row['version']))


def command(args, *, cwd, env=None):
    result = subprocess.run(args, cwd=cwd, env=env, capture_output=True, text=True)
    if result.returncode:
        # Tool diagnostics can contain module-cache paths and credentials.
        raise RuntimeError('Command failed: ' + Path(args[0]).name + ' (diagnostics withheld)')
    return result.stdout


def source_hash(root):
    names = command(['git', 'ls-files', '-z', '--cached', '--others', '--exclude-standard'], cwd=root)
    digest = hashlib.sha256()
    for name in sorted(set(names.split('\0')) - {''}):
        path = root / name
        if path.is_symlink() or not path.is_file():
            raise ValueError('Source contains a symlink or missing tracked file')
        digest.update(name.encode('utf-8') + b'\0' + path.read_bytes() + b'\0')
    return digest.hexdigest()


def save_json(path, value):
    content = json.dumps(value, indent=2, ensure_ascii=False) + '\n'
    if private_value(value):
        raise ValueError('Confidential or local information in generated metadata')
    with path.open('x', encoding='utf-8', newline='\n') as output:
        output.write(content)


def generate(root, output, targets):
    if output.exists() and (not output.is_dir() or any(output.iterdir())):
        raise ValueError('Output must be a new or empty dedicated directory')
    before = source_hash(root)
    revision = command(['git', 'rev-parse', 'HEAD'], cwd=root).strip()
    dirty = bool(command(['git', 'status', '--porcelain'], cwd=root).strip())
    modules = json.JSONDecoder()
    controlled = dict(os.environ, GOFLAGS='', GOWORK='off')
    data = command(['go', 'list', '-m', '-json', 'all'], cwd=root, env=controlled)
    while data.strip():
        module, end = modules.raw_decode(data.lstrip())
        data = data.lstrip()[end:]
        if module.get('Replace'):
            raise ValueError('Module replacement requires a separate provenance review')

    with tempfile.TemporaryDirectory(prefix='fedispan-artifacts-') as temporary:
        temporary = Path(temporary)
        host = dict(controlled, GOBIN=str(temporary))
        host['GOOS'] = command(['go', 'env', 'GOHOSTOS'], cwd=root).strip()
        host['GOARCH'] = command(['go', 'env', 'GOHOSTARCH'], cwd=root).strip()
        command(['go', 'install', TOOL], cwd=root, env=host)
        tool = temporary / ('cyclonedx-gomod.exe' if host['GOOS'] == 'windows' else 'cyclonedx-gomod')
        stage = temporary / 'stage'
        stage.mkdir()
        license_text = (root / 'LICENSE').read_bytes()
        (stage / 'LICENSE').write_bytes(license_text)
        records = []
        for target in targets:
            environment = dict(controlled, GOOS=target, GOARCH='amd64', CGO_ENABLED='0')
            filename = 'fedispan-' + target + '-amd64'
            binary = stage / filename
            build = ['go', 'build', '-trimpath', '-buildvcs=false', '-o', str(binary), './cmd/fedispan']
            command(build, cwd=root, env=environment)
            repeated = temporary / (filename + '-repeat')
            build[build.index('-o') + 1] = str(repeated)
            command(build, cwd=root, env=environment)
            checksum = hashlib.sha256(binary.read_bytes()).hexdigest()
            if checksum != hashlib.sha256(repeated.read_bytes()).hexdigest():
                raise ValueError('Repeated build produced different bytes')
            bom = json.loads(command([
                str(tool), 'app', '-json', '-licenses', '-std', '-noserial',
                '-notimestamp', '-output-version', '1.6', '-main', 'cmd/fedispan',
            ], cwd=root, env=environment))
            validate_bom(bom)
            bom['metadata']['component']['licenses'] = [{'license': {'id': 'MIT'}}]
            properties = {item['name']: item['value']
                          for item in bom['metadata']['component'].get('properties', [])}
            for name, expected in [('GOOS', target), ('GOARCH', 'amd64'), ('CGO_ENABLED', '0')]:
                if properties.get('cdx:gomod:build:env:' + name) != expected:
                    raise ValueError('SBOM build constraints do not match the binary target')
            inventory = license_inventory(bom)
            save_json(stage / (filename + '.cdx.json'), bom)
            save_json(stage / (filename + '.licenses.json'), {
                'status': 'detected evidence only; distribution review required',
                'dependencies': inventory,
            })
            records.append({'target': target + '/amd64', 'cgo_enabled': False,
                            'binary': filename, 'sha256': checksum,
                            'repeated_build_matches': True, 'components': len(inventory)})
            print(target + '/amd64: build, repeated-build comparison, SBOM and inventory PASS', flush=True)
        bundled = []
        for path in sorted((root / 'internal/federation/contexts').glob('*')):
            if path.is_file():
                bundled.append({'path': path.relative_to(root).as_posix(),
                                'sha256': hashlib.sha256(path.read_bytes()).hexdigest()})
        if before != source_hash(root):
            raise ValueError('Source changed during artifact generation')
        save_json(stage / 'manifest.json', {
            'release_approved': False, 'source_revision': revision, 'source_dirty': dirty,
            'product_license': 'MIT',
            'product_license_sha256': hashlib.sha256(license_text).hexdigest(),
            'source_sha256': before, 'sbom_tool': TOOL, 'targets': records,
            'bundled_contexts_and_notices': bundled,
            'controlled_build': {'GOFLAGS': '', 'GOWORK': 'off', 'buildvcs': False, 'trimpath': True},
            'limitations': ['Same-environment repeated build only; not independent reproducibility.',
                            'Detected licenses do not establish distribution compliance.',
                            'Signing and publication remain unapproved.'],
        })
        checksums = ''.join(hashlib.sha256(path.read_bytes()).hexdigest() + '  ' + path.name + '\n'
                            for path in sorted(stage.iterdir()))
        (stage / 'SHA256SUMS').write_text(checksums, encoding='utf-8', newline='\n')
        output.mkdir(parents=True, exist_ok=True)
        for path in sorted(stage.iterdir()):
            with (output / path.name).open('xb') as destination:
                destination.write(path.read_bytes())
        print('Artifacts are local, unsigned and not approved for publication.', flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--output', type=Path, required=True)
    parser.add_argument('--target', action='append', choices=['linux', 'freebsd'])
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[1]
    try:
        generate(root, args.output.resolve(), sorted(set(args.target or ['linux', 'freebsd'])))
    except (ValueError, RuntimeError, OSError, json.JSONDecodeError) as error:
        # Never echo external diagnostics or paths to the user's environment.
        print('Artifact generation failed: ' + (str(error) if isinstance(error, (ValueError, RuntimeError))
                                               else type(error).__name__), file=sys.stderr)
        return 1
    return 0


if __name__ == '__main__':
    raise SystemExit(main())
