"""Collect licenses from the Go toolchain and the linked release dependencies."""

import json
from pathlib import Path
import subprocess
import sys


def go(*args):
    return subprocess.check_output(["go", *args], text=True)


def notices(directory):
    return sorted(
        path for path in directory.iterdir()
        if path.is_file()
        and path.name.upper().startswith(("LICENSE", "NOTICE", "COPYING", "PATENTS"))
    )


output, overlay = map(Path, sys.argv[1:])
goroot = Path(go("env", "GOROOT").strip())
vendor = goroot / "src" / "vendor"
template = (
    "{{if and .Module (not .Module.Main)}}"
    "{{.Module.Path}} {{.Module.Version}}\t{{.Module.Dir}}\t{{.Dir}}"
    "{{else if .Standard}}Go toolchain\t" + str(goroot) + "\t{{.Dir}}{{end}}"
)
packages = go("list", "-buildvcs=false", "-mod=readonly", "-deps", "-f", template, "./cmd/foliolet")
groups = {"Go toolchain": {(goroot, path) for path in notices(goroot)}}

for line in packages.splitlines():
    if not line:
        continue
    name, root, directory = line.split("\t")
    root, directory = Path(root), Path(directory)
    if root == goroot and not directory.is_relative_to(vendor):
        continue
    files = groups.setdefault(name, set())
    while directory.is_relative_to(root):
        files.update((root, path) for path in notices(directory))
        if directory == root:
            break
        directory = directory.parent

with output.open("wb") as stream:
    for name, files in sorted(groups.items()):
        if not files:
            sys.exit(f"No license found for {name}")
        for root, path in sorted(files):
            stream.write(f"\n--- {name} / {path.relative_to(root)} ---\n\n".encode())
            stream.write(path.read_bytes())
            stream.write(b"\n")

# The working tree stays clean and simultaneous packaging runs can each embed
# the target-specific license file.
destination = Path("cmd/foliolet/THIRD_PARTY_NOTICES.txt").resolve()
overlay.write_text(json.dumps({"Replace": {str(destination): str(output.resolve())}}))
