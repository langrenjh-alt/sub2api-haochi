"""Build the Linux/amd64 East service from a clean, tested checkout and its Vite dist."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess as sp
import sys
import tempfile
import zipfile

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
OLD = HERE.parent / 'east-king-oauth-20261213'
WEB = Path('backend/internal/web/dist')
MIGRATION = 'backend/migrations/266_usage_lifecycle.sql'
READINESS_MIGRATION = 'backend/migrations/268_local_ipv6_readiness.sql'
NAME = '0.2.29-east'


def sha(b):
    return hashlib.sha256(b).hexdigest()


def require(ok, why):
    if not ok:
        raise RuntimeError(why)


def git(*args):
    return sp.check_output(['git', *args], cwd=ROOT).decode('utf-8')


def snapshot(tmp):
    spec = json.loads((OLD / 'release.json').read_text(encoding='utf-8'))
    files = git('ls-files', '-z', '--', 'backend', 'docs/legal').split('\0')
    for name in filter(None, files):
        source = ROOT / name
        require(not source.is_symlink() and ROOT in source.resolve().parents, 'unexpected file ' + name)
        dest = tmp / name
        dest.parent.mkdir(parents=True, exist_ok=True)
        if name == MIGRATION:
            # The original deployment encoded only the first 22 line endings as CRLF.
            parts = source.read_bytes().replace(b'\r\n', b'\n').split(b'\n')
            for n in spec['eol'][name]:
                parts[n] += b'\r'
            dest.write_bytes(b'\n'.join(parts))
        elif name == READINESS_MIGRATION:
            # Match the first release of 268 without changing the LF checkout.
            dest.write_bytes(source.read_bytes().replace(b'\r\n', b'\n').replace(b'\n', b'\r\n'))
        else:
            shutil.copyfile(source, dest)
    migration_hashes = {f.name: sha(f.read_bytes().strip()) for f in (tmp/'backend/migrations').glob('*.sql')}
    frozen = json.loads((HERE / 'migration-checksums.json').read_text(encoding='utf-8'))
    require(migration_hashes == frozen, 'migration checksums differ from 0.2.29-east')
    return migration_hashes


def embed(tmp):
    dst = tmp/WEB
    require((ROOT/WEB/'index.html').is_file(), 'build the frontend first')
    shutil.copytree(ROOT/WEB, dst)
    known = json.loads((HERE/'legacy-checksums.json').read_text(encoding='utf-8'))
    for archive in (OLD/'legacy-web.zip', HERE/'previous-assets.zip'):
        with zipfile.ZipFile(archive) as bundle:
            for name in bundle.namelist():
                require(re.fullmatch(r'assets/[-\w.]+\.(js|css|svg|woff2?|ttf|png|webp)', name), name)
                data = bundle.read(name)
                require(known.get(name) == sha(data), 'invalid legacy asset ' + name)
                file = dst/name
                if file.exists():
                    require(sha(file.read_bytes()) == sha(data), 'asset collision ' + name)
                else:
                    file.write_bytes(data)
    result = {p.relative_to(dst).as_posix(): sha(p.read_bytes()) for p in dst.rglob('*') if p.is_file()}
    require(known.items() <= result.items(), 'missing legacy assets')
    return result


def build():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--output', type=Path, default=ROOT/'backend/bin/east')
    parser.add_argument('--bridge', action='store_true', help='build a temporary gateway with singleton jobs paused')
    args = parser.parse_args()
    out = args.output.resolve()
    require(not out.exists() and not out.with_suffix('.json').exists(), 'choose an unused output path')
    require(not args.bridge or out.name.endswith('-bridge'), 'use a -bridge suffix for the temporary executable')
    require(not git('status','--porcelain','--','backend','frontend','docs/legal','deploy/east-0.2.29'),
            'commit the tested source before building')
    rev = git('rev-parse','HEAD').strip()
    date = git('show','-s','--format=%cs','HEAD').strip()
    env = dict(os.environ, GOWORK='off', GOFLAGS='', GOOS='linux', GOARCH='amd64', CGO_ENABLED='0', GOAMD64='v1')
    version = NAME + ('-bridge' if args.bridge else '')
    with tempfile.TemporaryDirectory(prefix='east-229-') as directory:
        base = Path(directory)
        src = base/'snapshot'
        migrations = snapshot(src)
        ui = embed(src)
        cmd = ['go','build','-mod=readonly','-trimpath','-buildvcs=false','-tags','embed','-p','4']
        if args.bridge:
            overlay = sp.check_output([sys.executable, str(HERE/'bridge_overlay.py'), '--backend',
                                       str(src/'backend'), '--out-dir', str(base)], text=True).strip()
            cmd.append('-overlay='+overlay)
        flags = f'-s -w -X main.Version={version} -X main.Commit={rev} -X main.Date={date}'
        sp.run(cmd+['-ldflags',flags,'-o',str(base/'east'),'./cmd/server'],cwd=src/'backend',env=env,check=True)
        out.parent.mkdir(parents=True, exist_ok=True)
        with out.open('xb') as dest, (base/'east').open('rb') as source:
            shutil.copyfileobj(source,dest)
        out.chmod(0o755)
        info = dict(version=version, revision=rev, sha256=sha(out.read_bytes()), migrations=migrations, ui=ui)
        out.with_suffix('.json').write_text(json.dumps(info,sort_keys=True,indent=2), encoding='utf-8')
        print(version, rev[:12], info['sha256'], len(ui), 'assets', len(migrations), 'migrations')


if __name__ == '__main__':
    build()
