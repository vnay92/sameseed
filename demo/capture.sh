#!/usr/bin/env bash
# Regenerates demo/outputs/ — the real terminal output the slide deck
# embeds. Run from the repo root with docker available:
#
#   ./demo/capture.sh
#
# The deck (talk/make_deck.py) reads these files at build time, so
# slides always show what the code actually printed.
set -uo pipefail
cd "$(dirname "$0")/.."
OUT=demo/outputs
mkdir -p "$OUT"

# The three showcase seeds (see README "Stage runbook"):
#   415 → conservation violated (credit lost-update)
#   63  → negative balance (debit check-then-act)
#   357 → double refund (response lost + retry, key ignored)
LOST_UPDATE_SEED=415
NEGATIVE_SEED=63
DOUBLE_REFUND_SEED=357

cap() { # cap <file> <command...>  — record "$ command" plus its output
  local file="$1"; shift
  echo "\$ $*" >"$OUT/$file"
  "$@" >>"$OUT/$file" 2>&1
  echo "captured $OUT/$file"
}

cap 00-make-up.txt              make up
cap 01-make-test.txt            make test
cap 02-make-test-race.txt       make test-race
cap 03-make-test-integration.txt make test-integration
cap 04-make-dst-broken.txt      make dst                       || true
cap 05-dst-seed${DOUBLE_REFUND_SEED}-run1.txt make dst SEED=$DOUBLE_REFUND_SEED || true
cap 06-dst-seed${DOUBLE_REFUND_SEED}-run2.txt make dst SEED=$DOUBLE_REFUND_SEED || true
cap 08-dst-seed${DOUBLE_REFUND_SEED}-safe.txt make dst-fixed SEED=$DOUBLE_REFUND_SEED
cap 09-make-dst-fixed.txt       make dst-fixed
cap 11-dst-seed${LOST_UPDATE_SEED}-lost-update.txt make dst SEED=$LOST_UPDATE_SEED || true
cap 12-dst-seed${NEGATIVE_SEED}-negative.txt       make dst SEED=$NEGATIVE_SEED   || true

# 07: proof that the same seed is byte-identical, twice. Compare the
# simulation events (trace + digest lines); go test's own wall-clock
# timing lines are the only thing that may differ between runs.
{
  echo "\$ make dst SEED=$DOUBLE_REFUND_SEED   # run 1"
  grep '^== events=' "$OUT/05-dst-seed${DOUBLE_REFUND_SEED}-run1.txt"
  echo "\$ make dst SEED=$DOUBLE_REFUND_SEED   # run 2"
  grep '^== events=' "$OUT/06-dst-seed${DOUBLE_REFUND_SEED}-run2.txt"
  echo "\$ diff <(events of run 1) <(events of run 2)"
  if diff <(grep -E '^\[t=|^==' "$OUT/05-dst-seed${DOUBLE_REFUND_SEED}-run1.txt") \
          <(grep -E '^\[t=|^==' "$OUT/06-dst-seed${DOUBLE_REFUND_SEED}-run2.txt") >/dev/null; then
    n=$(grep -cE '^\[t=' "$OUT/05-dst-seed${DOUBLE_REFUND_SEED}-run1.txt")
    echo "identical: all $n events, byte for byte — same schedule, same faults, same bug"
  else
    echo "DIFFER — determinism is broken, do not ship this deck"
  fi
} >"$OUT/07-digest-comparison.txt"
echo "captured $OUT/07-digest-comparison.txt"

# 10: how big is the simulator, really?
{
  echo "\$ wc -l internal/sim/sim.go internal/sim/store.go internal/sim/workload.go internal/sim/invariants.go"
  wc -l internal/sim/sim.go internal/sim/store.go internal/sim/workload.go internal/sim/invariants.go
  echo
  echo "\$ wc -l internal/sim/sim_test.go   # the sweep + determinism tests"
  wc -l internal/sim/sim_test.go
} >"$OUT/10-wc-sim.txt"
echo "captured $OUT/10-wc-sim.txt"

echo "done: $(ls "$OUT" | wc -l | tr -d ' ') files in $OUT"
