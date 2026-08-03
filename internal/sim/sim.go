// Package sim is a tiny deterministic simulation harness for the
// wallet service, in the style of TigerBeetle's VOPR and FoundationDB's
// simulator — just very small.
//
// The whole trick is three pieces:
//
//  1. A cooperative scheduler. Every simulated client is a goroutine,
//     but exactly one is ever runnable: tasks park at yield points and
//     a seeded PRNG decides who wakes next. Same seed → same schedule.
//  2. Simulated dependencies behind the service's own ports: a store
//     that yields and injects faults on every call, a virtual clock,
//     a counter for IDs. The service code cannot tell.
//  3. Invariants checked over the final store state — properties that
//     must hold on EVERY schedule, not examples for one schedule.
//
// Every scheduling decision, store call and fault goes into a trace;
// an FNV-1a digest of the trace proves two runs of a seed are
// byte-identical.
package sim

import (
	"context"
	"errors"
	"fmt"
	"hash"
	"hash/fnv"
	"math/rand"
	"time"

	"github.com/vnay92/sameseed/internal/store/memory"
	"github.com/vnay92/sameseed/internal/wallet"
)

// ErrTimeout is what a client sees when the simulated network eats a
// request or a response. The caller cannot know whether the operation
// was applied — exactly like a real timeout.
var ErrTimeout = errors.New("simulated timeout: no response from store")

// Config controls one simulated universe.
type Config struct {
	Seed           int64
	Clients        int     // concurrent virtual clients
	OpsPerClient   int     // logical operations per client
	Accounts       int     // wallet accounts, acc-1..acc-N
	InitialBalance int64   // genesis balance per account, in paise
	RequestLoss    float64 // P(store call lost before applying)
	ResponseLoss   float64 // P(result lost AFTER applying) — drives retry bugs
	ExtraLatency   float64 // P(one extra yield in flight)
	MaxAttempts    int     // tries per logical op, timeouts only
	Safe           bool    // WALLET_SAFE: use the atomic+idempotent paths
	Verbose        bool    // print the trace live
}

func DefaultConfig(seed int64) Config {
	return Config{
		Seed:           seed,
		Clients:        2,
		OpsPerClient:   3,
		Accounts:       4,
		InitialBalance: 500,
		RequestLoss:    0.005,
		ResponseLoss:   0.01,
		ExtraLatency:   0.10,
		MaxAttempts:    3,
	}
}

// Stats summarize a run for humans; they play no part in checking.
type Stats struct {
	Ops, OK, Rejected, TimedOut, GaveUp int
	RequestsLost, ResponsesLost         int
}

// Result of one simulated universe.
type Result struct {
	Seed       int64
	Safe       bool
	Events     int
	Digest     string
	Trace      []string
	Violations []Violation
	Stats      Stats
}

// task is one virtual client. It parks on its resume channel; the
// scheduler owns who runs.
type task struct {
	id     int
	resume chan struct{}
}

type taskEvent struct {
	t    *task
	done bool
}

type Sim struct {
	cfg    Config
	rng    *rand.Rand
	start  time.Time
	now    time.Time
	events chan taskEvent
	cur    *task // the one runnable task; only valid while it runs

	store       *SimStore
	svc         *wallet.Service
	ids         int
	refundables []string // debit txn ids clients know about (shared!)
	stats       Stats

	digest hash.Hash64
	log    []string
}

// simClock and simIDs are the deterministic implementations of the
// wallet's Clock and IDGen ports.
type simClock struct{ s *Sim }

func (c simClock) Now() time.Time { return c.s.now }

type simIDs struct{ s *Sim }

func (g simIDs) NewID() string { g.s.ids++; return fmt.Sprintf("txn-%06d", g.s.ids) }

// Run executes one universe and checks the invariants.
func Run(cfg Config) Result {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s := &Sim{
		cfg:    cfg,
		rng:    rand.New(rand.NewSource(cfg.Seed)),
		start:  start,
		now:    start,
		events: make(chan taskEvent),
		digest: fnv.New64a(),
	}
	s.store = &SimStore{sim: s, inner: memory.New()}
	s.svc = wallet.NewWithMode(s.store, simClock{s}, simIDs{s}, cfg.Safe)

	s.genesis()
	fns := make([]func(), cfg.Clients)
	for i := range fns {
		id := i + 1
		fns[i] = func() { s.clientLoop(id) }
	}
	s.schedule(fns)

	violations := s.checkInvariants()
	return Result{
		Seed:       cfg.Seed,
		Safe:       cfg.Safe,
		Events:     len(s.log),
		Digest:     fmt.Sprintf("fnv1a:%016x", s.digest.Sum64()),
		Trace:      s.log,
		Violations: violations,
		Stats:      s.stats,
	}
}

// genesis funds the accounts directly in the inner store (no faults):
// balance plus a matching ledger row, so conservation holds at t=0.
func (s *Sim) genesis() {
	ctx := context.Background()
	for i := 1; i <= s.cfg.Accounts; i++ {
		id := fmt.Sprintf("acc-%d", i)
		_ = s.store.inner.CreateAccount(ctx, wallet.Account{ID: id, Balance: s.cfg.InitialBalance})
		_ = s.store.inner.InsertTransaction(ctx, wallet.Transaction{
			ID: fmt.Sprintf("genesis-%d", i), AccountID: id,
			Kind: wallet.KindCredit, Amount: s.cfg.InitialBalance, CreatedAt: s.now,
		})
		s.trace("genesis: %s funded with %d", id, s.cfg.InitialBalance)
	}
}

// schedule is the whole scheduler. Tasks hand control back at yield
// points; the seeded PRNG picks who continues. Exactly one goroutine
// is runnable at any moment, so execution is deterministic and the
// race detector stays quiet.
func (s *Sim) schedule(fns []func()) {
	runnable := make([]*task, 0, len(fns))
	for i, fn := range fns {
		t := &task{id: i + 1, resume: make(chan struct{})}
		runnable = append(runnable, t)
		go func() {
			<-t.resume
			fn()
			s.events <- taskEvent{t: t, done: true}
		}()
	}
	for len(runnable) > 0 {
		i := s.rng.Intn(len(runnable))
		t := runnable[i]
		s.advanceClock()
		s.cur = t
		s.trace("sched: wake client %d", t.id)
		t.resume <- struct{}{}
		ev := <-s.events
		if ev.done {
			s.trace("sched: client %d done", ev.t.id)
			runnable = append(runnable[:i], runnable[i+1:]...)
		}
	}
}

// pause parks the current task and lets the scheduler pick who runs
// next. Every yield point in the simulation funnels through here.
func (s *Sim) pause() {
	t := s.cur
	s.events <- taskEvent{t: t, done: false}
	<-t.resume
}

func (s *Sim) advanceClock() {
	s.now = s.now.Add(time.Duration(200+s.rng.Intn(1300)) * time.Microsecond)
}

// trace records one event: into the log, into the digest, and to
// stdout when replaying verbosely.
func (s *Sim) trace(format string, args ...any) {
	line := fmt.Sprintf("[t=%7.3fs] ", s.now.Sub(s.start).Seconds()) + fmt.Sprintf(format, args...)
	_, _ = s.digest.Write([]byte(line))
	_, _ = s.digest.Write([]byte{'\n'})
	s.log = append(s.log, line)
	if s.cfg.Verbose {
		fmt.Println(line)
	}
}
