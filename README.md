# sameseed — Deterministic Simulation Testing, demoed on a wallet

Demo code for the GopherCon India (Hyderabad) talk **“Deterministic
Simulation Testing: Breaking My Wallet So Yours Doesn’t.”**

This repo is a small wallet service (Fiber + squirrel + MySQL 8, money
in integer paise) that passes every test you would normally write —
unit, handler, integration, all of it under `-race` — and still loses
money in production-shaped conditions. Then it runs inside a
**534-line deterministic simulator** (TigerBeetle/FoundationDB style,
just tiny) that finds the bugs in seconds and replays any failure
byte-for-byte from a seed.

Three bugs are planted in the service layer. They are *logical races
through the database*, not data races — every store is internally
mutex/transaction-safe, which is why `-race` stays green:

1. **Credit — lost update.** Read balance, add in Go, write it back.
   Two concurrent credits: one vanishes.
2. **Debit — negative balance.** Check `balance >= amount`, then
   atomically subtract. Two concurrent debits both pass the check.
3. **Refund — double refund.** Check the `refunded` flag, credit the
   money, insert the refund row, *then* set the flag — and the
   `Idempotency-Key` header is accepted but never read. A lost
   response plus a client retry refunds twice.

`WALLET_SAFE=1` switches the service to the fixed paths: each
operation is one atomic store call (single SQL transaction with
`SELECT … FOR UPDATE` and conditional `UPDATE … WHERE balance >= ?` /
`WHERE refunded = 0`), and idempotency keys make retries return the
original result. Same API, same tests — and the simulator goes green
on every seed.

## Architecture

The service touches **no** MySQL, `time.Now`, `rand` or `uuid`
directly. Everything goes through three little interfaces in
[`internal/wallet/ports.go`](internal/wallet/ports.go) — that is the
entire trick that makes simulation possible:

```
                 HTTP (Fiber)  internal/api
                      │
              wallet.Service   internal/wallet
        credit · debit · refund (plain sequential code)
                      │
      ┌──── Store · Clock · IDGen (ports.go) ────┐
      │                                          │
  production                               simulation
  MySQL 8 + squirrel                       SimStore (faults+yields)
  time.Now                                 virtual clock
  google/uuid                              txn-000042 counter
  cmd/server                               internal/sim  (534 lines)
```

The simulator (`internal/sim`) is a classic single-threaded
cooperative simulation:

- **Scheduler** — every virtual client is a goroutine, but exactly one
  is ever runnable. Tasks park at yield points; a seeded PRNG picks
  who wakes. Same seed → same schedule, and the race detector stays
  happy because all handoffs are channel handshakes.
- **Yield points** — every simulated store call yields at least once
  (request travel), sometimes more (random extra latency). That is
  where interleavings come from.
- **Fault injection** — per store call: *request lost* (op not
  applied, caller times out) and *response lost* (op **applied**,
  caller still times out — this is what drives the retry bugs).
- **Virtual clock + deterministic IDs** — no wall time anywhere.
- **Invariants** — checked on the final store state, no oracle needed:
  conservation of money (balance == ledger sum), no negative balance,
  at most one refund per transaction. One invariant per planted bug.
- **Trace + digest** — every scheduling decision, store op and fault
  is logged; an FNV-1a digest proves two runs of a seed are
  byte-identical (`TestDeterminism` asserts this on every
  `go test ./...`).

## Quickstart

Needs Go 1.22+, Docker, make. MySQL listens on host port **3307** so a
locally installed MySQL never collides.

```sh
make up                 # start MySQL 8 (applies schema.sql)
make test               # unit + handler + sim-determinism tests: green
make test-race          # same under -race: green (the bugs are not data races)
make test-integration   # same scenarios against real MySQL: green
make run                # HTTP server on :8080 (WALLET_SAFE=1 make run for fixed mode)
```

Poke it:

```sh
ACC=$(curl -s -X POST localhost:8080/accounts | jq -r .id)
curl -s -X POST -H 'Content-Type: application/json' -H 'Idempotency-Key: op-1' \
     -d '{"amount":1000}' localhost:8080/accounts/$ACC/credit
DEB=$(curl -s -X POST -H 'Content-Type: application/json' \
     -d '{"amount":300}' localhost:8080/accounts/$ACC/debit | jq -r .id)
curl -s -X POST localhost:8080/transactions/$DEB/refund
curl -s localhost:8080/accounts/$ACC
```

## The simulator

```sh
make dst                # sweep seeds 1..500 — FAILS in broken mode
make dst SEED=357       # deterministic verbose replay of one seed
make dst-fixed          # same sweep with WALLET_SAFE=1 — green
make dst SEEDS=2000     # bigger sweep if you have 3 more seconds
```

Real numbers from this repo (captured in [`demo/outputs/`](demo/outputs/),
regenerate with `./demo/capture.sh`):

```
== sweep done: 500 seeds, 353 passed, 147 failed
== failing seeds by invariant: conservation=113 negative-balance=12 double-refund=34
```

## Stage runbook

In order, exactly what the talk does:

1. `make test` → green. `make test-race` → green.
   `make test-integration` → green against real MySQL.
   *“I have every test I know how to write.”*
2. `make dst` → boom: 147 of 500 universes end with corrupted money,
   failing seeds printed, one line each.
3. `make dst SEED=415` → bug 1, the lost update: both clients read
   `balance=500`, one writes 700, the other writes 900. ₹2 gone.
4. `make dst SEED=63` → bug 2, negative balance: the trace even shows
   the insufficient-funds check *working* sequentially right before
   two concurrent debits both pass it. `acc-2 balance=-500`.
5. `make dst SEED=357` → bug 3, double refund: response lost, client
   retries with the same Idempotency-Key… which nobody reads.
   Run it **twice** — `events=73 digest=fnv1a:04abaff56ff655f4` both
   times, byte-identical.
6. `make dst-fixed SEED=357` → same seed, same schedule, same faults,
   fixed code: green. `make dst-fixed` → all 500 seeds green.

## Applying DST to your own code

1. **Inject time, randomness and IO.** Define `Store`/`Clock`/`IDGen`
   -sized interfaces for whatever your service touches. You probably
   already do half of this for unit tests.
2. **Keep request handling sequential.** No goroutines or sleeps
   inside a request; concurrency lives in the harness, not the logic.
3. **Write a one-runnable-at-a-time scheduler.** Goroutines + two
   channels + a seeded `math/rand`. Ours is ~80 lines including the
   trace; the whole harness is 534.
4. **Inject faults where the real world injects them.** Timeouts where
   the caller can’t know if the op applied are the highest-value fault
   — they exercise every retry path you have.
5. **Write invariants, not examples.** “Money is conserved” finds bugs
   you didn’t know you planted; `assert balance == 700` only finds the
   one you did.
6. **Sweep seeds in CI overnight**, and print the seed on failure.
   A failing seed is a bug report that reproduces every single time.

**What it won’t catch:** the simulator is only as honest as its fault
model. Ours never crashes the process mid-operation, never reorders
two requests from the same client, never partially applies a single
store call, and models the DB as one atomic box — real MySQL has
isolation levels, deadlocks and replication lag. DST complements
integration tests and chaos testing; it does not replace them. (Our
planted bugs are service-level, so they reproduce against real MySQL
too — the sim just finds them a few million times faster.)

## Repo layout

```
cmd/server/           wire Fiber + MySQL + real clock + uuid
internal/wallet/      types, ports (Store/Clock/IDGen), service (both modes)
internal/api/         Fiber handlers + routes (+ app.Test tests)
internal/store/mysql/ squirrel implementation (+ integration tests, tag: integration)
internal/store/memory/ thread-safe in-memory store
internal/sim/         the simulator: scheduler, faults, workload, invariants
demo/                 capture.sh + outputs/ (real terminal output used by the deck)
talk/                 make_deck.py → dst-gophercon.pptx
schema.sql, docker-compose.yml, Makefile
```
