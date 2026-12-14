"""Black-box checks for source builds and extracted Terra distributions."""
import argparse
import json
from pathlib import Path
import shutil
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[1]
CREATE = 'Create main.tf in the empty directory. Add exactly one terraform_data resource named marker with input = "hello". Use valid HCL and no external providers. Validate it.'
RENAME = 'Call rename_resource with from="terraform_data.service" and new="edge". Keep history with a moved block. Validate the staged change.'


def expect(condition, message):
    if not condition:
        raise RuntimeError(message)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path)
    parser.add_argument("--scanners", action="store_true", help="Run all eight installed scanners on synthetic AWS resources")
    parser.add_argument("--model", action="store_true", help="Make live model calls on synthetic data, with provider validation enabled")
    args = parser.parse_args()
    binary = args.binary.resolve()

    def run(root, *argv, code=0, stdin=None):
        proc = subprocess.run([binary, "-C", root, *argv], input=stdin, text=True,
                              capture_output=True, timeout=240)
        expect(proc.returncode == code, f"{argv[0]} returned {proc.returncode}. {proc.stderr[:900]}")
        return proc.stdout

    def apply(root, patch):
        subprocess.run(["git", "apply", "--check", "-"], cwd=root, input=patch, text=True, check=True)
        subprocess.run(["git", "apply", "-"], cwd=root, input=patch, text=True, check=True)

    def verify_rename(root, patch):
        expect("moved {" in patch and "terraform_data.edge.input" in patch, "missing migration or caller")
        apply(root, patch)
        run(root, "verify")
        expect("2 passed" in run(root, "review", "test"), "contract tests did not pass")

    with tempfile.TemporaryDirectory() as tmp:
        base = Path(tmp)
        app = base / "application"
        app.mkdir()
        (app / "calc.py").write_text("def add(a, b): return a + b\n")
        (app / "test_calc.py").write_text("from calc import add\nassert add(4, 2) == 6\nprint('passed')\n")
        expect("passed" in run(app, "run", "python3 test_calc.py && touch build-output"), "source test failed")
        expect(not (app / "build-output").exists(), "command ran on working tree")
        print("PASS  application tests in a temporary source copy", flush=True)
        example = ROOT / "examples/hello"
        root = base / "rename"
        shutil.copytree(example, root)
        verify_rename(root, run(root, "rename", "terraform_data.service", "edge"))
        print("PASS  address migration, Git patch, Terraform validation and both plan-only tests", flush=True)

        changes = [
            {"type": "aws_db_instance", "change": {"actions": ["create"], "after": {"publicly_accessible": True}}},
            {"type": "google_storage_bucket", "change": {"actions": ["create"], "after": {"uniform_bucket_level_access": False}}},
            {"type": "azurerm_storage_container", "change": {"actions": ["create"], "after": {"container_access_type": "blob"}}},
        ]
        data = json.dumps({"format_version": "1.2", "resource_changes": changes})
        results = json.loads(run(root, "-json", "policy", code=2, stdin=data))
        failed = {r["id"] for r in results if r["status"] == "fail"}
        expect({"3.2.3", "AZ.4", "GCP.2"} <= failed, "expected cloud controls missing")
        print("PASS  AWS, Azure and Google Cloud policy selection", flush=True)

        bad = base / "findings"
        bad.mkdir()
        (bad / "main.tf").write_text('resource "aws_db_instance" "test" {\n  publicly_accessible = true\n  storage_encrypted = false\n  engine = "mysql"\n}\nresource "aws_s3_bucket" "logs" { acl = "public-read" }\n')
        expect("AWS04" in run(bad, "check", code=2), "public database was missed")
        print("PASS  built-in HCL security checks", flush=True)
        if args.scanners:
            reports = json.loads(run(bad, "-json", "review", "all", code=2))
            expect(len(reports) == 8, "expected eight scanner reports")
            for r in reports:
                expected = "pass" if r["tool"] == "gitleaks" else "findings"
                expect(r["status"] == expected, f'{r["tool"]} reported {r["status"]}')
            print("PASS  all eight scanners executed", flush=True)
        if args.model:
            new = base / "new"
            new.mkdir()
            patch = run(new, "-steps", "7", "-allow-verify", "-edit", CREATE)
            expect(not list(new.iterdir()), "agent wrote to disk")
            apply(new, patch)
            expect("terraform_data.marker" in run(new, "inspect"), "wrong resource")
            expect('"hello"' in (new / "main.tf").read_text(), "wrong input")
            run(new, "verify")
            print("PASS  live creation", flush=True)
            live = base / "live"
            shutil.copytree(example, live)
            verify_rename(live, run(live, "-steps", "7", "-allow-verify", "-edit", RENAME))
            print("PASS  live migration", flush=True)


if __name__ == "__main__":
    main()

