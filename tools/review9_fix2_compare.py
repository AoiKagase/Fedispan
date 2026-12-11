"""Compare local, instrumented source copies; never modify either input tree.

Run with Python 3 and Go on PATH, supplying extracted baseline/current trees,
the current repository as --harness, a fresh --work directory, and the address
of a disposable Redis. Results stay outside the repository in --work.
"""

import argparse
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys


CYCLE_SOURCE = '''package store
import("context";"testing")
func TestReview9Fix2DeleteCycleMeasurements(t *testing.T) {
 s:=lifecycleStore(t)
 review9Fix2Backlog(t,s,10000)
 for cycle:=1;cycle<=1000;cycle++ {
  candidates,err:=s.PrepareEnqueue(context.Background(),now(),64)
  if err!=nil{t.Fatal(err)}
  for _,c:=range candidates {
   if c.Job.DeliveryID=="late-delete"{t.Logf("delete_after_10000 cycle=%d",cycle);return}
  }
  // Drain the selected ordinary window so each cycle has normal free slots.
  // This measures SQLite selection, not an HTTP delivery or queue delay.
  for _,c:=range candidates{if err:=s.Finish(context.Background(),c.Job,"sent","");err!=nil{t.Fatal(err)}}
 }
 t.Fatal("Delete not selected within 1000 cycles")
}
'''


def replace_once(path, old, new):
    source = path.read_text()
    if source.count(old) != 1:
        raise RuntimeError(f"instrumentation anchor changed: {path.name}")
    path.write_text(source.replace(old, new))


def instrument(tree, harness):
    relay = tree / "internal/relay"
    for name in ("review9_fix2_performance_test.go", "review9_fix2_trace_test.go"):
        shutil.copyfile(harness / "internal/relay" / name, relay / name)
    replace_once(relay / "review9_fix2_trace_test.go",
                 "var review9Fix2Instrumented = false",
                 "var review9Fix2Instrumented = true")
    outbox = relay / "outbox.go"
    for line in (
        "\tcandidates, e := s.PrepareEnqueue(ctx, at.Unix(), limit)\n",
        "\t\tcandidates, err := s.PrepareEnqueue(store.OutboxContext(ctx), time.Now().Unix(), batch*8)\n",
    ):
        replace_once(outbox, line, line + "\treview9Fix2Reservation(candidates)\n")
    delivery = relay / "relay.go"
    for line, mark in (
        ("\tdefer a.release(host)\n", 2),
        ("\t_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))\n", 3),
    ):
        replace_once(delivery, line, line + f"\treview9Fix2Mark(j,{mark})\n")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("base", "current", "harness", "work", "redis"):
        parser.add_argument("--" + name, required=True)
    parser.add_argument("--trials", type=int, default=2)
    args = parser.parse_args()
    if args.trials < 1:
        parser.error("at least one trial is required")
    work = Path(args.work).resolve()
    for name in ("base", "current", "harness"):
        source = Path(getattr(args, name)).resolve()
        if source == work or source in work.parents:
            parser.error("work must be outside all input trees")
        if name != "harness" and (source / ".git").exists():
            parser.error("base/current must be extracted tracked-source archives")
    work.mkdir(parents=True, exist_ok=False)
    env = dict(os.environ, FEDISPAN_TEST_REDIS_ADDR=args.redis,
               FEDISPAN_REVIEW9_PERFORMANCE="1")
    for label in ("base", "current"):
        tree = work / label
        shutil.copytree(getattr(args, label), tree)
        instrument(tree, Path(args.harness))
        # The baseline lacks the new cursor-free regression file. Copy only
        # its fixture and measurement, adapting the throttle reset to a no-op.
        if label == "base":
            tests = (Path(args.harness) / "internal/store/review9_fix2_window_test.go").read_text()
            functions = []
            for name in ("review9Fix2Backlog", "TestReview9Fix2CandidateCycleMeasurements"):
                match = re.search(r"(?ms)^func " + name + r"\(.*?(?=^func |\Z)", tests)
                if match is None:
                    raise RuntimeError("measurement function missing")
                functions.append(match.group().replace("s.enqueueControlChecked = time.Time{}", "_ = time.Time{}"))
            (tree / "internal/store/review9_fix2_measure_test.go").write_text(
                'package store\nimport("context";"fmt";"os";"testing";"time")\n' + "\n".join(functions))
        (tree / "internal/store/review9_fix2_cycles_test.go").write_text(CYCLE_SOURCE)
        for trial in range(1, args.trials + 1):
            for package, test in (("./internal/store", "(TestReview9Fix2CandidateCycleMeasurements|TestReview9Fix2DeleteCycleMeasurements)"),
                                  ("./internal/relay", "TestReview9Fix2StageE2E")):
                log = work / f"{label}-{trial}-{package.rsplit('/', 1)[1]}.log"
                print(f"START {label} trial={trial} package={package}", flush=True)
                with log.open("w") as output:
                    result = subprocess.run(
                        ["go", "test", package, "-run", "^" + test + "$", "-count=1", "-v", "-timeout=20m"],
                        cwd=tree, env=env, stdout=output, stderr=subprocess.STDOUT, check=False)
                # Show bounded summaries, not environment-specific diagnostics.
                for line in log.read_text().splitlines():
                    if any(key in line for key in ("fix2_e2e", "fix2_stages", "cycle_mean_ms", "delete_after_10000", "FAIL", "SKIP")):
                        print(line, flush=True)
                print(f"END {label} trial={trial} exit={result.returncode}", flush=True)
                if result.returncode:
                    raise SystemExit(result.returncode)


if __name__ == "__main__":
    try:
        main()
    except (OSError, RuntimeError) as error:
        # Do not echo filesystem paths from environment-specific exceptions.
        print(f"Comparison failed: {type(error).__name__}", file=sys.stderr)
        raise SystemExit(1) from None
