"""Assemble the internal, portable Apple Silicon distribution in a clean directory."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import platform
import shutil
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[1]
PACKAGE = "Terra-0.1.0-macos-arm64"
HOMEBREW = {
    "terraform": ("1.15.6", "e4ef32a653f0d58cb5c53e4b4cbaa59e1dd0496aab4965d08a218e9579f6cea7"),
    "trivy": ("0.71.1", "777573971f4e66b815f9357be4e47152b32cfdcabcb4b4c1dd1eb534e78256b3"),
    "tfsec": ("1.28.14", "2fe972e5c5361ebfdd42667846bdda1901f96a28b4612ea5f630ab55dc11bf29"),
    "tflint": ("0.61.0", "4983332c4f2165477119bfa75c10056afbfbb0e14239c5f4180b9b1297af017d"),
    "terrascan": ("1.19.9", "6e425192573e4c0b1640dba9b8d100eecd2904f09da7751a026c67f930ff50a6"),
    "kics": ("1.5.1", "eae1d0ca54393a3aab25d2b30dfb2deaf26c4b4f7ed0ec543951f75524662861"),
}
DOWNLOADS = {
    "gitleaks": ("8.30.1", "https://github.com/gitleaks/gitleaks/releases/download/v8.30.1/gitleaks_8.30.1_darwin_arm64.tar.gz", "b40ab0ae55c505963e365f271a8d3846efbc170aa17f2607f13df610a9aeb6a5"),
    "conftest": ("0.71.1", "https://github.com/open-policy-agent/conftest/releases/download/v0.71.1/conftest_0.71.1_Darwin_arm64.tar.gz", "e1cc50d2590b6c5e3da6912666a71264bae82d60bdd62d7ae2b99971ccc8eedd"),
    "policies": ("1.19.9", "https://codeload.github.com/tenable/terrascan/tar.gz/refs/tags/v1.19.9", "13c120a63d7024ca8c54422e047424e318622625336ed77b2c1a36ef5fb1441c"),
}


def run(*args, **kwargs):
    subprocess.run(args, check=True, **kwargs)


def sha(path):
    if path.is_symlink():
        return hashlib.sha256(("symlink:" + os.readlink(path)).encode()).hexdigest()
    with path.open("rb") as fp:
        return hashlib.file_digest(fp, "sha256").hexdigest()


def install_tools(dest, cache):
    lib = dest / "libexec"
    notices = dest / "licenses"
    support = dest / "support"
    for folder in (lib, notices, support):
        folder.mkdir(parents=True)
    for name, (_, expected) in HOMEBREW.items():
        tool = Path(shutil.which(name) or name).resolve(strict=True)
        if sha(tool) != expected:
            raise RuntimeError(f"Unreviewed {name} binary, check pinned Homebrew build")
        shutil.copy(tool, lib / name)
        prefix = tool.parents[1]
        for pattern in ("LICENSE*", "NOTICE*"):
            for src in prefix.glob(pattern):
                shutil.copy(src, notices / (name + "-" + src.name))
        if name == "kics":
            shutil.copytree(prefix / "share/kics/assets", support / "kics")
    for name, (_, url, expected) in DOWNLOADS.items():
        src = cache / (name + ".tgz")
        if not src.exists():
            run("curl", "-fsSL", "--retry", "3", url, "-o", src)
        if sha(src) != expected:
            raise RuntimeError(f"Wrong checksum for {name}")
        if name == "policies":
            (support / "terrascan").mkdir()
            run("tar", "-xzf", src, "-C", support / "terrascan", "--strip-components=5",
                "terrascan-1.19.9/pkg/policies/opa/rego")
        else:
            run("tar", "-xzf", src, "-C", lib, name)
            with (notices / (name + "-LICENSE")).open("wb") as out:
                run("tar", "-xOf", src, "LICENSE", stdout=out)
    attribution = dest / "internal/policy/aws"
    attribution.mkdir(parents=True)
    for filename in ("LICENSE", "NOTICE.md"):
        shutil.copy(ROOT / "internal/policy/aws" / filename, attribution)
    versions = {k: v[0] for k, v in {**HOMEBREW, **DOWNLOADS}.items()}
    versions.update({"checkov": "3.3.0", "python": "3.12.16"})
    (dest / "versions.json").write_text(json.dumps(versions, indent=2) + "\n")
    modules = subprocess.check_output(["go", "list", "-m", "-f", "{{.Path}} {{.Dir}}", "all"], text=True)
    for line in modules.splitlines()[1:]:
        mod, _, path = line.partition(" ")
        if path:
            for src in Path(path).glob("LICENSE*"):
                if src.is_file():
                    shutil.copy(src, notices / (mod.replace("/", "-") + "-" + src.name))


def install_checkov(dest, cache):
    python_home = cache / "python"
    os.environ.update(UV_CACHE_DIR=str(cache / "cache"), UV_PYTHON_INSTALL_DIR=str(python_home))
    run("uv", "python", "install", "--no-bin", "3.12.16")
    root = python_home / "cpython-3.12.16-macos-aarch64-none"
    support = dest / "support"
    shutil.copytree(root, support / "python", symlinks=True, ignore=shutil.ignore_patterns("__pycache__"))
    for config in (support / "python/lib/python3.12").glob("_sysconfigdata_*.py"):
        data = config.read_text().replace(str(root), "@TERRA_PYTHON@")
        data += """
import sys
build_time_vars = {k: v.replace('@TERRA_PYTHON@', sys.prefix) if isinstance(v, str) else v for k, v in build_time_vars.items()}
"""
        config.write_text(data)
    target = support / "checkov"
    run("uv", "pip", "install", "--python", root / "bin/python3.12", "--target", target,
        "--link-mode", "copy", "--requirement", ROOT / "packaging/checkov.lock")
    shutil.rmtree(target / "bin")
    shutil.copy(ROOT / "packaging/checkov.lock", support)
    wrapper = dest / "libexec/checkov"
    wrapper.write_text("""#!/bin/sh
set -eu
support="$(cd "$(dirname "$0")/../support" && pwd)"
exec "$support/python/bin/python3.12" -I -S -B -c '
import sys
sys.path.insert(0,sys.argv.pop(1))
from checkov.main import Checkov
sys.exit(Checkov().run())
' "$support/checkov" "$@"
""")
    wrapper.chmod(0o755)


def assemble(dest, cache):
    install_tools(dest, cache)
    install_checkov(dest, cache)
    for name in ("examples", "docs"):
        shutil.copytree(ROOT / name, dest / name, ignore=shutil.ignore_patterns(".terraform", "*.tfstate*", "*.tfplan", "*.tfvars", ".DS_Store"))
    for name in ("README.md", "SECURITY.md", "THIRD_PARTY.md", "CONTRIBUTING.md"):
        shutil.copy(ROOT / name, dest / name)
    manifest = dest / "manifest.json"
    files = {str(p.relative_to(dest)): sha(p) for p in sorted(dest.rglob("*")) if p.is_file() or p.is_symlink()}
    manifest.write_text(json.dumps(files, indent=1) + "\n")
    ldflags = "-s -w -X github.com/SomnaiseResearch/terra/internal/bundle.Digest=" + sha(manifest)
    run("go", "build", "-trimpath", "-ldflags", ldflags, "-o", dest / "terra", "./cmd/terra")
    env = {"HOME": str(cache / "empty-home"), "PATH": "/usr/bin:/bin", "CHECKPOINT_DISABLE": "1"}
    Path(env["HOME"]).mkdir(exist_ok=True)
    run(dest / "terra", "integrity", env=env)
    run(dest / "terra", "-C", dest / "examples/hello", "verify", env=env)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--cache", type=Path)
    args = parser.parse_args()
    if (platform.system(), platform.machine()) != ("Darwin", "arm64"):
        raise SystemExit("The current bundle pins Darwin arm64 executables")
    os.chdir(ROOT)
    out = args.out.resolve()
    out.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory() as tmp:
        cache = (args.cache or Path(tmp)).resolve()
        cache.mkdir(exist_ok=True, parents=True)
        dest = Path(tmp) / PACKAGE
        assemble(dest, cache)
        archive = out / (PACKAGE + ".tar.gz")
        os.environ["COPYFILE_DISABLE"] = "1"
        run("tar", "-czf", archive, "-C", dest.parent, PACKAGE)
        print(sha(archive), archive.name)


if __name__ == "__main__":
    main()

