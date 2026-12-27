#!/usr/bin/env python3
# SPDX-License-Identifier: Apache-2.0
"""Collect redistribution notices from the linked modules and production UIs.

Run after make ui-elm ui-mantine with the release Go toolchain. Packages that
omit license files in npm distributions use reviewed, versioned source copies
in ng/licenses/frontend. Fail closed on new missing notices.
"""
import argparse
from collections import defaultdict
import gzip
import json
import os
from pathlib import Path
import re
import shutil
import subprocess


ROOT = Path("ng/licenses")
TARGET = ROOT / "third-party.txt"
SUPPLEMENTS = {
    "font-awesome": "font-awesome",
    "@bufbuild/protobuf": "protobuf-es",
    "@connectrpc/connect": "connect-es",
    "@connectrpc/connect-web": "connect-es",
    "@connectrpc/connect-query-core": "connect-query-es",
    "@connectrpc/connect-query": "connect-query-es",
    "react-remove-scroll-bar": "react-remove-scroll-bar",
}
notices = defaultdict(set)


def add(label, text):
    text = "\n".join(line.rstrip() for line in text.strip("\n").splitlines())
    if not text.strip():
        raise ValueError(f"Empty license or notice for {label}")
    notices[text].add(label)


def collect(name, directory):
    files = [p for p in directory.iterdir() if p.is_file() and
             re.match("licen[cs]e|copyright|notice|patents|copying", p.name, re.I)
             and p.suffix != ".go"]
    if not any(re.match("licen[cs]e|copying", f.name, re.I) for f in files):
        raise ValueError(f"No license found for {name}")
    mpl = False
    for file in files:
        text = file.read_text()
        add(f"{name} / {file.name}", text)
        if re.search(r"Mozilla Public License", text, re.I):
            mpl = True
    return mpl


def go(sources):
    installed = Path(subprocess.check_output(["go", "env", "GOROOT"], text=True).strip())
    for filename in ("LICENSE", "PATENTS", "lib/time/README"):
        add("Go distribution / " + filename, (installed / filename).read_text())
    modules = {}
    for arch in ("amd64", "arm64"):
        lines = subprocess.check_output([
            "go", "list", "-mod=readonly", "-deps", "-tags", "netgo,timetzdata", "-f",
            "{{if and .Module (not .Module.Main)}}{{.Module.Path}} {{.Module.Version}} {{.Module.Dir}}{{end}}",
            "./cmd/alertmanager", "./cmd/amtool"],
            text=True, env={**os.environ, "GOOS": "linux", "GOARCH": arch, "CGO_ENABLED": "0"})
        for line in lines.splitlines():
            if line:
                module, version, directory = line.split(" ", 2)
                modules[module] = (version, Path(directory))
    if not modules:
        raise ValueError("No Go modules discovered")
    for module, (version, directory) in sorted(modules.items()):
        if collect(module, directory) and sources:
            # Make the complete unmodified MPL sources available with the release.
            dest = sources / f"{module}@{version}"
            shutil.copytree(directory, dest)
            # The Go cache is read-only. Leave the staging tree removable.
            for current, _, _ in os.walk(dest):
                Path(current).chmod(0o755)
    print(f"Collected notices for {len(modules)} Go modules")


def npm(name, root, version=None):
    package = root / name
    metadata = json.loads((package / "package.json").read_text())
    if metadata["name"] != name or (version and version != metadata["version"]):
        raise ValueError(f"Inconsistent package identity: {name}")
    if name in SUPPLEMENTS:
        supplement = ROOT / "frontend" / f"{SUPPLEMENTS[name]}-{metadata['version']}.txt"
        if not supplement.is_file() or supplement.stat().st_size < 500:
            raise ValueError(f"Review missing notice {supplement} for {name}")
        add(f"npm {name}", f"See frontend/{supplement.name} ({metadata['license']})")
    else:
        collect(f"npm {name}", package)
    if name == "@bufbuild/protobuf":
        # The varint implementation is separately licensed under BSD-3-Clause.
        notice = (package / "dist/esm/wire/varint.js").read_text().split("/**", 1)[0]
        if "Copyright 2008 Google" not in notice or "Redistribution and use" not in notice:
            raise ValueError("Review the bundled varint license")
        add(f"npm {name} / varint.js", notice)


def ui():
    app = Path("ui/app")
    elm = json.loads((app / "elm.json").read_text())
    home = Path(os.getenv("ELM_HOME", Path.home() / ".elm"))
    for packages in elm["dependencies"].values():
        for name, version in packages.items():
            collect("Elm " + name, home / elm["elm-version"] / "packages" / name / version)
    for name in json.loads((app / "package.json").read_text())["dependencies"]:
        npm(name, app / "node_modules")
    with gzip.open(app / "dist/mantine/assets/third-party-licenses.txt.gz", "rt") as f:
        inventory = f.read()
    packages = re.findall(r"^Name: (.*)\nVersion: (.*)$", inventory, flags=re.M)
    if not packages or inventory.count("Name: ") != len(packages):
        raise ValueError("Inconsistent production Mantine dependency inventory")
    for name, version in packages:
        npm(name, Path("ui/mantine-ui/node_modules"), version)
    print(f"Collected notices for Elm and {len(packages)} bundled Mantine packages")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    options = parser.add_mutually_exclusive_group()
    options.add_argument("--check", action="store_true")
    options.add_argument("--sources", type=Path)
    args = parser.parse_args()
    go(args.sources)
    if args.sources:
        return
    ui()
    result = """Third-party redistribution notices for Alertmanager NG

Regenerate with ng/ci/licenses.py after building both UIs. Identical texts
are shared below. See go.mod, go.sum and the UI lockfiles for pinned versions.
Unmodified MPL-covered Go module sources are distributed in the corresponding
source archive under ng/third-party-sources at
https://github.com/alfanick/alertmanager-ng/releases
"""
    for text, names in sorted(notices.items(), key=lambda pair: sorted(pair[1])):
        result += "\n" + "=" * 72 + "\n" + "\n".join(sorted(names)) + "\n\n" + text + "\n"
    if args.check:
        if TARGET.read_text() != result:
            raise SystemExit(f"Outdated {TARGET}. Run ng/ci/licenses.py with the pinned Go toolchain.")
    else:
        TARGET.write_text(result)


if __name__ == "__main__":
    main()
