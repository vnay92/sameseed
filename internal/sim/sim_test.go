package sim

import (
	"fmt"
	"os"
	"strconv"
	"testing"
)

// TestDeterminism always runs in `go test ./...`: the same seed must
// produce a byte-identical trace and digest, twice. This is the
// property everything else stands on.
func TestDeterminism(t *testing.T) {
	for _, safe := range []bool{false, true} {
		a := Run(DefaultConfig(42).withSafe(safe))
		b := Run(DefaultConfig(42).withSafe(safe))
		if a.Digest != b.Digest {
			t.Fatalf("safe=%v: same seed, different digests: %s vs %s", safe, a.Digest, b.Digest)
		}
		if len(a.Trace) != len(b.Trace) {
			t.Fatalf("safe=%v: same seed, different trace lengths: %d vs %d", safe, len(a.Trace), len(b.Trace))
		}
		for i := range a.Trace {
			if a.Trace[i] != b.Trace[i] {
				t.Fatalf("safe=%v: traces diverge at event %d:\n  %s\n  %s", safe, i, a.Trace[i], b.Trace[i])
			}
		}
	}
	// And different seeds must actually explore different universes.
	if Run(DefaultConfig(1)).Digest == Run(DefaultConfig(2)).Digest {
		t.Fatal("seeds 1 and 2 produced identical traces — the PRNG is not wired in")
	}
}

func (c Config) withSafe(safe bool) Config { c.Safe = safe; return c }

// TestSimulation is the seed sweep. Gated behind DST=1 so plain
// `go test ./...` stays green:
//
//	make dst              sweep seeds 1..N (fails in broken mode)
//	make dst SEED=17      verbose deterministic replay of one seed
//	make dst-fixed        the same, with WALLET_SAFE=1
func TestSimulation(t *testing.T) {
	if os.Getenv("DST") != "1" {
		t.Skip("set DST=1 (make dst) to run the simulation sweep")
	}
	safe := os.Getenv("WALLET_SAFE") == "1"
	mode := "BROKEN"
	if safe {
		mode = "SAFE (WALLET_SAFE=1)"
	}

	if seedStr := os.Getenv("DST_SEED"); seedStr != "" {
		seed, err := strconv.ParseInt(seedStr, 10, 64)
		if err != nil {
			t.Fatalf("bad DST_SEED %q: %v", seedStr, err)
		}
		replaySeed(t, seed, safe, mode)
		return
	}
	sweep(t, safe, mode)
}

func replaySeed(t *testing.T, seed int64, safe bool, mode string) {
	cfg := DefaultConfig(seed)
	cfg.Safe = safe
	cfg.Verbose = true
	fmt.Printf("== DST replay · seed %d · mode %s\n", seed, mode)
	fmt.Printf("== config: %d clients × %d ops, %d accounts @ %d paise, loss req=%.1f%% resp=%.1f%%, %d attempts\n",
		cfg.Clients, cfg.OpsPerClient, cfg.Accounts, cfg.InitialBalance,
		cfg.RequestLoss*100, cfg.ResponseLoss*100, cfg.MaxAttempts)
	res := Run(cfg)
	st := res.Stats
	fmt.Printf("== events=%d digest=%s\n", res.Events, res.Digest)
	fmt.Printf("== stats: ops=%d ok=%d rejected=%d timeouts=%d gave-up=%d faults: req-lost=%d resp-lost=%d\n",
		st.Ops, st.OK, st.Rejected, st.TimedOut, st.GaveUp, st.RequestsLost, st.ResponsesLost)
	if len(res.Violations) == 0 {
		fmt.Printf("== all invariants hold on seed %d (%s)\n", seed, mode)
		return
	}
	fmt.Printf("== INVARIANT VIOLATED · seed %d (%s)\n", seed, mode)
	for _, v := range res.Violations {
		fmt.Printf("==   %s\n", v)
	}
	fmt.Printf("== replay:     make dst SEED=%d        (same seed → same trace, same digest)\n", seed)
	fmt.Printf("== fixed path: make dst-fixed SEED=%d  (WALLET_SAFE=1, same seed → green)\n", seed)
	t.Errorf("seed %d violated %d invariant(s)", seed, len(res.Violations))
}

func sweep(t *testing.T, safe bool, mode string) {
	n := 500
	if v := os.Getenv("DST_SEEDS"); v != "" {
		parsed, err := strconv.Atoi(v)
		if err != nil {
			t.Fatalf("bad DST_SEEDS %q: %v", v, err)
		}
		n = parsed
	}

	fmt.Printf("== DST sweep · seeds 1..%d · mode %s\n", n, mode)
	type failure struct {
		seed int64
		res  Result
	}
	var failures []failure
	byInvariant := map[string]int{}
	for seed := int64(1); seed <= int64(n); seed++ {
		cfg := DefaultConfig(seed)
		cfg.Safe = safe
		res := Run(cfg)
		if len(res.Violations) > 0 {
			failures = append(failures, failure{seed, res})
			seen := map[string]bool{}
			for _, v := range res.Violations {
				if !seen[v.Invariant] {
					seen[v.Invariant] = true
					byInvariant[v.Invariant]++
				}
			}
		}
	}

	const maxShown = 10
	for i, f := range failures {
		if i == maxShown {
			fmt.Printf("   … and %d more failing seeds\n", len(failures)-maxShown)
			break
		}
		fmt.Printf("   seed %4d  FAIL  %s\n", f.seed, f.res.Violations[0])
	}
	fmt.Printf("== sweep done: %d seeds, %d passed, %d failed\n", n, n-len(failures), len(failures))
	if len(failures) > 0 {
		fmt.Printf("== failing seeds by invariant: conservation=%d negative-balance=%d double-refund=%d\n",
			byInvariant["conservation"], byInvariant["negative-balance"], byInvariant["double-refund"])
		fmt.Printf("== replay any failure deterministically:  make dst SEED=%d\n", failures[0].seed)
		t.Errorf("%d/%d seeds violated invariants in mode %s", len(failures), n, mode)
	} else {
		fmt.Printf("== all invariants hold on every seed (%s)\n", mode)
	}
}
