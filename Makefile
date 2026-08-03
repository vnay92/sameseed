# Deterministic Simulation Testing demo — GopherCon India, Hyderabad.
#
#   make up               start MySQL 8 in docker (port 3307)
#   make test             the tests we'd normally write (all green)
#   make test-race        same, under the race detector (still green)
#   make test-integration same scenarios against real MySQL (green)
#   make dst              seed sweep in the simulator (FAILS in broken mode)
#   make dst SEED=17      deterministic replay of one seed, full trace
#   make dst-fixed        the sweep against WALLET_SAFE=1 (green)
#   make run              start the HTTP server against MySQL

MYSQL_DSN ?= wallet:wallet@tcp(127.0.0.1:3307)/wallet?parseTime=true
SEEDS     ?= 500

.PHONY: up down test test-race test-integration dst dst-fixed run

up:
	docker compose up -d --wait

down:
	docker compose down -v

test:
	go test ./... -count=1

test-race:
	go test -race ./... -count=1

test-integration:
	MYSQL_DSN='$(MYSQL_DSN)' go test -race -tags integration ./internal/store/mysql/ -count=1 -v

dst:
ifdef SEED
	@DST=1 DST_SEED=$(SEED) go test ./internal/sim/ -run TestSimulation -count=1 -v
else
	@DST=1 DST_SEEDS=$(SEEDS) go test ./internal/sim/ -run TestSimulation -count=1 -v
endif

dst-fixed:
ifdef SEED
	@WALLET_SAFE=1 DST=1 DST_SEED=$(SEED) go test ./internal/sim/ -run TestSimulation -count=1 -v
else
	@WALLET_SAFE=1 DST=1 DST_SEEDS=$(SEEDS) go test ./internal/sim/ -run TestSimulation -count=1 -v
endif

run:
	MYSQL_DSN='$(MYSQL_DSN)' go run ./cmd/server
