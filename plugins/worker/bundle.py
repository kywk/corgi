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


listing = subprocess.check_output(
    ["go", "list", "-deps", "-f",
     "{{if not .Standard}}{{.ImportPath}}\t{{.Dir}}\t{{.Module.Path}}\t{{.Module.Version}}"
     "\t{{.Module.GoVersion}}\t{{.Module.Dir}}{{end}}", "./cmd/worker-mcp"],
    cwd=ROOT, text=True)
local, vendored = [], {}
for line in sorted(filter(None, listing.splitlines())):
    package, directory, module, version, go_version, module_dir = line.split("\t")
    if module == MODULE:
        local.append(Path(directory))
    else:
        vendored.setdefault((module, version, go_version, Path(module_dir)), []).append((package, Path(directory)))


def sources(directory):
    # Assembly and headers are part of a package, for example websocket's masking.
    return sorted(path for pattern in ("*.go", "*.s", "*.h") for path in directory.glob(pattern)
                  if not path.name.endswith("_test.go"))


with io.BytesIO() as buffer:
    with tarfile.open(fileobj=buffer, mode="w") as archive:
        version = next(line for line in (ROOT / "go.mod").read_text().splitlines() if line.startswith("go "))
        requires = "".join(f"require {module} {tag}\n" for module, tag, _, _ in sorted(vendored))
        add(archive, "go.mod", f"module {MODULE}\n\n{version}\n\n{requires}".encode())
        for directory in local:
            for path in sources(directory):
                add(archive, path.relative_to(ROOT), path.read_bytes())
        modules = ""
        for (module, tag, go_version, module_dir), packages in sorted(vendored.items()):
            modules += f"# {module} {tag}\n## explicit; go {go_version}\n"
            licenses = sorted(module_dir.glob("LICENSE*"))
            if not licenses:
                raise ValueError(f"Offline bundle requires a license for {module}")
            for path in licenses:
                add(archive, Path("vendor", module, path.name), path.read_bytes())
            for package, directory in packages:
                modules += package + "\n"
                for path in sources(directory):
                    add(archive, Path("vendor", package, path.name), path.read_bytes())
        add(archive, "vendor/modules.txt", modules.encode())
    TARGET.write_bytes(gzip.compress(buffer.getvalue(), mtime=0))
