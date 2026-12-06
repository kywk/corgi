"""Refresh the offline worker source bundle from this checkout."""
import gzip
import io
from pathlib import Path
import subprocess
import tarfile

ROOT = Path(__file__).resolve().parents[2]
TARGET = Path(__file__).parent / "skills/corgi-worker/assets/worker-src.tar.gz"
MODULE = "github.com/whippet/corgi"


def add(archive, name, data):
    entry = tarfile.TarInfo(str(name))
    entry.size = len(data)
    archive.addfile(entry, io.BytesIO(data))


packages = subprocess.check_output(
    ["go", "list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", "./cmd/worker-mcp"],
    cwd=ROOT, text=True).split()
with io.BytesIO() as buffer:
    with tarfile.open(fileobj=buffer, mode="w") as archive:
        version = next(line for line in (ROOT / "go.mod").read_text().splitlines() if line.startswith("go "))
        add(archive, "go.mod", f"module {MODULE}\n\n{version}\n".encode())
        for package in sorted(packages):
            if not package.startswith(MODULE + "/"):
                raise ValueError(f"Offline bundle requires vendoring {package}")
            directory = ROOT / package[len(MODULE) + 1:]
            for path in sorted(directory.glob("*.go")):
                if not path.name.endswith("_test.go"):
                    add(archive, path.relative_to(ROOT), path.read_bytes())
    TARGET.write_bytes(gzip.compress(buffer.getvalue(), mtime=0))
