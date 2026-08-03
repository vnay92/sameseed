//go:build integration

// Integration tests against a real MySQL 8 (make up; make test-integration).
// They run the same scenarios as the unit tests — and the buggy paths
// pass here too, because the bugs need interleavings that sequential
// tests never produce.
package mysql_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"

	mysqlstore "github.com/vnay92/sameseed/internal/store/mysql"
	"github.com/vnay92/sameseed/internal/wallet"
)

const defaultDSN = "wallet:wallet@tcp(127.0.0.1:3307)/wallet?parseTime=true"

type fixedClock struct{ t time.Time }

func (c fixedClock) Now() time.Time { return c.t }

type seqIDs struct {
	prefix string
	n      int
}

func (g *seqIDs) NewID() string { g.n++; return fmt.Sprintf("%s-%04d", g.prefix, g.n) }

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("MYSQL_DSN")
	if dsn == "" {
		dsn = defaultDSN
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		if err = db.Ping(); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("MySQL not reachable at %s (did you run `make up`?): %v", dsn, err)
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func resetDB(t *testing.T, db *sql.DB) {
	t.Helper()
	for _, stmt := range []string{"DELETE FROM transactions", "DELETE FROM accounts"} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
}

func newService(t *testing.T, db *sql.DB, safe bool) *wallet.Service {
	prefix := "b"
	if safe {
		prefix = "s"
	}
	return wallet.NewWithMode(
		mysqlstore.New(db),
		fixedClock{t: time.Date(2026, 8, 3, 10, 0, 0, 0, time.UTC)},
		&seqIDs{prefix: prefix},
		safe,
	)
}

// The full business flow, in both modes, against real MySQL.
func TestWalletFlowAgainstMySQL(t *testing.T) {
	db := openDB(t)
	for _, safe := range []bool{false, true} {
		mode := "broken"
		if safe {
			mode = "safe"
		}
		t.Run(mode, func(t *testing.T) {
			resetDB(t, db)
			ctx := context.Background()
			svc := newService(t, db, safe)

			acc, err := svc.CreateAccount(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := svc.Credit(ctx, acc.ID, 1000, ""); err != nil {
				t.Fatal(err)
			}
			debit, err := svc.Debit(ctx, acc.ID, 400, "")
			if err != nil {
				t.Fatal(err)
			}
			if got, _ := svc.GetAccount(ctx, acc.ID); got.Balance != 600 {
				t.Fatalf("balance = %d, want 600", got.Balance)
			}

			if _, err := svc.Debit(ctx, acc.ID, 5000, ""); !errors.Is(err, wallet.ErrInsufficientFunds) {
				t.Fatalf("err = %v, want ErrInsufficientFunds", err)
			}

			refund, err := svc.Refund(ctx, debit.ID, "")
			if err != nil {
				t.Fatal(err)
			}
			if refund.Amount != 400 || refund.RefundsTxnID != debit.ID {
				t.Fatalf("bad refund: %+v", refund)
			}
			if _, err := svc.Refund(ctx, debit.ID, ""); !errors.Is(err, wallet.ErrAlreadyRefunded) {
				t.Fatalf("second refund: err = %v, want ErrAlreadyRefunded", err)
			}
			if got, _ := svc.GetAccount(ctx, acc.ID); got.Balance != 1000 {
				t.Fatalf("balance = %d, want 1000", got.Balance)
			}

			if _, err := svc.GetAccount(ctx, "acc-nope"); !errors.Is(err, wallet.ErrAccountNotFound) {
				t.Fatalf("err = %v, want ErrAccountNotFound", err)
			}
			if _, err := svc.Refund(ctx, "txn-nope", ""); !errors.Is(err, wallet.ErrTxnNotFound) {
				t.Fatalf("err = %v, want ErrTxnNotFound", err)
			}
		})
	}
}

// A retried request with the same Idempotency-Key must apply once and
// return the original transaction (safe mode).
func TestIdempotentRetryAgainstMySQL(t *testing.T) {
	db := openDB(t)
	resetDB(t, db)
	ctx := context.Background()
	svc := newService(t, db, true)

	acc, err := svc.CreateAccount(ctx)
	if err != nil {
		t.Fatal(err)
	}
	first, err := svc.Credit(ctx, acc.ID, 750, "retry-key-1")
	if err != nil {
		t.Fatal(err)
	}
	retry, err := svc.Credit(ctx, acc.ID, 750, "retry-key-1")
	if err != nil {
		t.Fatal(err)
	}
	if retry.ID != first.ID {
		t.Fatalf("retry created %s, want original %s", retry.ID, first.ID)
	}
	if got, _ := svc.GetAccount(ctx, acc.ID); got.Balance != 750 {
		t.Fatalf("balance = %d, want 750 (applied once)", got.Balance)
	}
}

// Under real OS-level concurrency the safe paths hold: FOR UPDATE +
// conditional UPDATEs serialize everything.
func TestSafeModeConcurrencyAgainstMySQL(t *testing.T) {
	db := openDB(t)
	resetDB(t, db)
	ctx := context.Background()
	store := mysqlstore.New(db)

	if err := store.CreateAccount(ctx, wallet.Account{ID: "acc-conc", Balance: 1000}); err != nil {
		t.Fatal(err)
	}

	// 20 concurrent atomic credits of 50.
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, err := store.ApplyCredit(ctx, wallet.Transaction{
				ID: fmt.Sprintf("c-%03d", n), AccountID: "acc-conc",
				Kind: wallet.KindCredit, Amount: 50, CreatedAt: time.Now(),
			})
			if err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	if acc, _ := store.GetAccount(ctx, "acc-conc"); acc.Balance != 2000 {
		t.Fatalf("balance = %d, want 2000 — a credit was lost", acc.Balance)
	}

	// Two concurrent refunds of the same debit: exactly one wins.
	if _, err := store.ApplyDebit(ctx, wallet.Transaction{
		ID: "d-race", AccountID: "acc-conc", Kind: wallet.KindDebit, Amount: 300, CreatedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func(n int) {
			_, err := store.ApplyRefund(ctx, wallet.Transaction{
				ID: fmt.Sprintf("r-race-%d", n), Kind: wallet.KindRefund,
				RefundsTxnID: "d-race", CreatedAt: time.Now(),
			})
			errs <- err
		}(i)
	}
	var won, lost int
	for i := 0; i < 2; i++ {
		switch err := <-errs; {
		case err == nil:
			won++
		case errors.Is(err, wallet.ErrAlreadyRefunded):
			lost++
		default:
			t.Fatalf("unexpected refund error: %v", err)
		}
	}
	if won != 1 || lost != 1 {
		t.Fatalf("refund race: %d applied, %d rejected — want exactly 1 and 1", won, lost)
	}
	if acc, _ := store.GetAccount(ctx, "acc-conc"); acc.Balance != 2000 {
		t.Fatalf("balance = %d, want 2000 after debit+single refund", acc.Balance)
	}
}
