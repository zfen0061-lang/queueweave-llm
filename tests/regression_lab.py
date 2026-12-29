"""Reproduce a real scheduling regression in an isolated developer exercise.

Default: create a temporary broken copy, show one expected failure and verify
the canonical version. --exercise NEW_DIRECTORY creates a persistent exercise
instead. Only the selected Go packages and go.mod are copied. No originals are
changed. Requires Python 3.10+ and Go on PATH for the default check.
"""
import argparse
import os
from pathlib import Path
import shutil
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[1]
TEST = "TestExpiredLaneCannotPassEarlierTenantOnReentry"


def prepare(dest):
    dest.mkdir(exist_ok=False)
    shutil.copyfile(ROOT / "go.mod", dest / "go.mod")
    for name in ("sched", "gateway"):
        target = dest / "internal" / name
        target.mkdir(parents=True)
        for src in (ROOT / "internal" / name).glob("*.go"):
            shutil.copyfile(src, target / src.name)
    pool = dest / "internal/gateway/pool.go"
    original = pool.read_text(encoding="utf-8")
    condition = "g.queue.Len() != 0 && !now.Before(g.checkAfter)"
    if original.count(condition) != 1:
        raise RuntimeError("Source changed. Review the exercise before running it.")
    mutated = original.replace(condition, "g.queue.Len() == g.stats.Capacity && !now.Before(g.checkAfter)")
    pool.write_text(mutated, encoding="utf-8")
    (dest / "README.md").write_text(
        "# QueueWeave debugging exercise\n\n"
        "This disposable training copy intentionally contains one admission bug. "
        "An idle tenant may jump ahead of a waiting tenant. Reproduce the failure, "
        "write down your hypothesis and fix the implementation. Keep the test assertions.\n\n"
        "```sh\ngo test ./internal/gateway -run " + TEST +
        " -count=1\ngo test ./...\ngo test -race ./...\n```\n", encoding="utf-8")


def check(root):
    return subprocess.run(
        ["go", "test", "./internal/gateway", "-run", "^"+TEST+"$", "-count=1", "-v"],
        cwd=root, text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
        timeout=180, env=dict(os.environ, GOENV="off", GOPROXY="off", GOWORK="off", GOTOOLCHAIN="local"))


def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--exercise", type=Path, help="create a new directory and leave it for practice")
    args = ap.parse_args()
    if args.exercise:
        dest = args.exercise.resolve()
        if dest.exists() or dest.is_relative_to(ROOT):
            ap.error("Choose a new directory outside the project.")
        prepare(dest)
        print("Created",dest)
        return
    with tempfile.TemporaryDirectory(prefix="queueweave-exercise-") as tmp:
        copied = Path(tmp) / "exercise"
        prepare(copied)
        red = check(copied)
        if red.returncode == 0 or "returning tenant inherited its expired lane position" not in red.stdout:
            raise RuntimeError("Missing the expected regression\n"+red.stdout)
        print("EXPECTED FAILURE (isolated exercise)\n"+red.stdout)
    green = check(ROOT)
    if green.returncode or "--- PASS: "+TEST not in green.stdout:
        raise RuntimeError("Reference implementation failed\n"+green.stdout)
    print("REFERENCE (original sources unchanged)\n"+green.stdout)


if __name__ == "__main__":
    main()
