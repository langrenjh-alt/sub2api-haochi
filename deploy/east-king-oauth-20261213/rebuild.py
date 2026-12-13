"""Apply only a verified production delta to a new, separate release directory."""
import hashlib, json, shutil, subprocess, sys, tempfile
from pathlib import Path

kit = Path(__file__).resolve().parent
out = Path(sys.argv[1]).resolve()
base = out.parent / "smartws-ui-20261211"
changes = json.loads((kit / "source-hashes.json").read_text(encoding="utf-8"))
patch = kit / "DIFF_FILE.patch"

def digest(p):
    return hashlib.sha256(p.read_bytes().replace(b"\r\n", b"\n")).hexdigest() if p.exists() else None

if out.exists() or not (base / "backend/go.mod").is_file():
    raise SystemExit("Missing release baseline or target already exists")
if hashlib.sha256(patch.read_bytes()).hexdigest() != "183d5989a595fd4933e8d1595fb34446305fb7a5bfc56d2af80d83b2d50fe185":
    raise SystemExit("Unexpected patch hash")
with tempfile.TemporaryDirectory(prefix="east-check-") as tmp:
    stage = Path(tmp)
    for name, v in changes.items():
        if not name.startswith("backend/internal/") or ".." in Path(name).parts:
            raise SystemExit("Invalid source path")
        src = base / name
        if digest(src) != v["original"]:
            raise SystemExit("Wrong baseline: " + name)
        if src.exists():
            (stage / name).parent.mkdir(parents=True, exist_ok=True)
            (stage / name).write_bytes(src.read_bytes().replace(b"\r\n", b"\n"))
    subprocess.run(["git", "apply", "--whitespace=nowarn", str(patch)], cwd=stage, check=True)
    for name, v in changes.items():
        if digest(stage / name) != v["modified"]:
            raise SystemExit("Output mismatch: " + name)
    out.mkdir()
    shutil.copytree(base / "backend", out / "backend")
    for name in changes:
        (out / name).parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(stage / name, out / name)
    for name in ["gate.py", "suite.py", "results.py"]:
        shutil.copyfile(kit / name, out / name)
print("Verified and applied", len(changes), "changes:", out)
