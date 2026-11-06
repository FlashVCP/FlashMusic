#!/usr/bin/env python3
"""Check the standalone SDK snapshot; --sync SOURCE_REPO imports only pinned git blobs."""
import argparse
import hashlib
import json
from pathlib import Path
import subprocess

PIN = "cc88d148b5a94098400b3f72b6a10b41678a2283"
ROOT = Path(__file__).resolve().parents[1] / "third_party" / "vcp-device"
PACKAGES = ("edgemedia", "edgemediacrypto")
MODULE = b"module vcp\n\ngo 1.23\n\nrequire (\n\tfilippo.io/edwards25519 v1.1.0\n\tgolang.org/x/crypto v0.19.0\n\tgolang.org/x/sys v0.26.0 // indirect\n)\n"

def git(repo, *args):
    return subprocess.check_output(["git", "-C", str(repo), *args])

def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--sync", type=Path, metavar="SOURCE_REPO")
    args = parser.parse_args()
    if args.sync:
        paths = git(args.sync, "ls-tree", "-r", "--name-only", PIN, *["backend/pkg/" + p for p in PACKAGES]).decode().splitlines()
        sources = [p for p in paths if p.endswith(".go") and not p.endswith("_test.go")]
        files = {}
        for source in sources:
            raw = git(args.sync, "show", PIN + ":" + source).replace(b"\r\n", b"\n")
            relative = source.removeprefix("backend/")
            destination = ROOT / relative
            destination.parent.mkdir(parents=True, exist_ok=True)
            destination.write_bytes(raw)
            files[relative] = {"source": source, "sha256": hashlib.sha256(raw).hexdigest(), "bytes": len(raw)}
        ROOT.mkdir(parents=True, exist_ok=True)
        (ROOT / "go.mod").write_bytes(MODULE)
        sums = git(args.sync, "show", PIN + ":backend/go.sum").decode().splitlines()
        sums = [s for s in sums if s.split()[0] in ("filippo.io/edwards25519", "golang.org/x/crypto", "golang.org/x/sys") and s.split()[1].removesuffix("/go.mod") in ("v1.1.0", "v0.19.0", "v0.26.0")]
        (ROOT / "go.sum").write_text("\n".join(sums) + "\n", encoding="utf-8", newline="\n")
        for relative in ("go.mod", "go.sum"):
            raw = (ROOT / relative).read_bytes()
            files[relative] = {"source": "snapshot dependency metadata", "sha256": hashlib.sha256(raw).hexdigest(), "bytes": len(raw)}
        manifest = {"sourceCommit": PIN, "normalization": "CRLF to LF only", "scope": "whole non-test edgemedia + edgemediacrypto; shared package helpers are inseparable without editing reviewed source", "files": files}
        (ROOT / "source-manifest.json").write_text(json.dumps(manifest, indent=2) + "\n", encoding="utf-8", newline="\n")
    manifest = json.loads((ROOT / "source-manifest.json").read_text(encoding="utf-8"))
    if manifest["sourceCommit"] != PIN:
        raise SystemExit("wrong source commit")
    actual = {p.relative_to(ROOT).as_posix() for p in ROOT.rglob("*") if p.is_file()}
    if actual != set(manifest["files"]) | {"source-manifest.json"}:
        raise SystemExit("snapshot inventory mismatch")
    for relative, entry in manifest["files"].items():
        raw = (ROOT / relative).read_bytes().replace(b"\r\n", b"\n")
        if hashlib.sha256(raw).hexdigest() != entry["sha256"] or len(raw) != entry["bytes"]:
            raise SystemExit("snapshot hash mismatch: " + relative)
    print(f"SDK snapshot verified: {PIN}; {len(manifest['files'])} files, {sum(e['bytes'] for e in manifest['files'].values())} bytes")

if __name__ == "__main__":
    main()
