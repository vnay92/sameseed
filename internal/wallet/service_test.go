package wallet_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/vnay92/sameseed/internal/store/memory"
	"github.com/vnay92/sameseed/internal/wallet"
)

// fixedClock and seqIDs are the test doubles for the Clock and IDGen
// ports — the same trick the simulator uses.
type fixedClock struct{ t time.Time }

func (c fixedClock) Now() time.Time { return c.t }

type seqIDs struct{ n int }

func (g *seqIDs) NewID() string { g.n++; return fmt.Sprintf("t-%04d", g.n) }

func newService(safe bool) *wallet.Service {
	return wallet.NewWithMode(
		memory.New(),
		fixedClock{t: time.Date(2026, 8, 3, 10, 0, 0, 0, time.UTC)},
		&seqIDs{},
		safe,
	)
}

// Every scenario runs in both modes: sequentially, the buggy paths and
// the safe paths are indistinguishable. That is the point of the talk.
func inBothModes(t *testing.T, name string, fn func(t *testing.T, svc *wallet.Service)) {
	for _, safe := range []bool{false, true} {
		mode := "broken"
		if safe {
			mode = "safe"
		}
		t.Run(fmt.Sprintf("%s/%s", name, mode), func(t *testing.T) {
			fn(t, newService(safe))
		})
	}
}

func TestCreateAndGetAccount(t *testing.T) {
	inBothModes(t, "create", func(t *testing.T, svc *wallet.Service) {
		ctx := context.Background()
		acc, err := svc.CreateAccount(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if acc.Balance != 0 {
			t.Fatalf("new account balance = %d, want 0", acc.Balance)
		}
		got, err := svc.GetAccount(ctx, acc.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got != acc {
			t.Fatalf("got %+v, want %+v", got, acc)
		}
	})
	inBothModes(t, "unknown", func(t *testing.T, svc *wallet.Service) {
		_, err := svc.GetAccount(context.Background(), "acc-nope")
		if !errors.Is(err, wallet.ErrAccountNotFound) {
			t.Fatalf("err = %v, want ErrAccountNotFound", err)
		}
	})
}

func TestCredit(t *testing.T) {
	inBothModes(t, "happy", func(t *testing.T, svc *wallet.Service) {
		ctx := context.Background()
		acc, _ := svc.CreateAccount(ctx)
		txn, err := svc.Credit(ctx, acc.ID, 500, "")
		if err != nil {
			t.Fatal(err)
		}
		if txn.Kind != wallet.KindCredit || txn.Amount != 500 {
			t.Fatalf("bad txn: %+v", txn)
		}
		got, _ := svc.GetAccount(ctx, acc.ID)
		if got.Balance != 500 {
			t.Fatalf("balance = %d, want 500", got.Balance)
		}
	})
	inBothModes(t, "invalid amount", func(t *testing.T, svc *wallet.Service) {
		ctx := context.Background()
		acc, _ := svc.CreateAccount(ctx)
		for _, amount := range []int64{0, -100} {
			if _, err := svc.Credit(ctx, acc.ID, amount, ""); !errors.Is(err, wallet.ErrInvalidAmount) {
				t.Fatalf("amount %d: err = %v, want ErrInvalidAmount", amount, err)
			}
		}
	})
	inBothModes(t, "unknown account", func(t *testing.T, svc *wallet.Service) {
		_, err := svc.Credit(context.Background(), "acc-nope", 100, "")
		if !errors.Is(err, wallet.ErrAccountNotFound) {
			t.Fatalf("err = %v, want ErrAccountNotFound", err)
		}
	})
}

func TestDebit(t *testing.T) {
	inBothModes(t, "happy", func(t *testing.T, svc *wallet.Service) {
		ctx := context.Background()
		acc, _ := svc.CreateAccount(ctx)
		_, _ = svc.Credit(ctx, acc.ID, 1000, "")
		txn, err := svc.Debit(ctx, acc.ID, 400, "")
		if err != nil {
			t.Fatal(err)
		}
		if txn.Kind != wallet.KindDebit || txn.Amount != 400 {
			t.Fatalf("bad txn: %+v", txn)
		}
		got, _ := svc.GetAccount(ctx, acc.ID)
		if got.Balance != 600 {
			t.Fatalf("balance = %d, want 600", got.Balance)
		}
	})
	inBothModes(t, "insufficient funds", func(t *testing.T, svc *wallet.Service) {
		ctx := context.Background()
		acc, _ := svc.CreateAccount(ctx)
		_, _ = svc.Credit(ctx, acc.ID, 300, "")
		if _, err := svc.Debit(ctx, acc.ID, 400, ""); !errors.Is(err, wallet.ErrInsufficientFunds) {
			t.Fatalf("err = %v, want ErrInsufficientFunds", err)
		}
		got, _ := svc.GetAccount(ctx, acc.ID)
		if got.Balance != 300 {
			t.Fatalf("failed debit moved money: balance = %d, want 300", got.Balance)
		}
	})
}

func TestRefund(t *testing.T) {
	inBothModes(t, "happy", func(t *testing.T, svc *wallet.Service) {
		ctx := context.Background()
		acc, _ := svc.CreateAccount(ctx)
		_, _ = svc.Credit(ctx, acc.ID, 1000, "")
		debit, _ := svc.Debit(ctx, acc.ID, 400, "")

		refund, err := svc.Refund(ctx, debit.ID, "")
		if err != nil {
			t.Fatal(err)
		}
		if refund.Kind != wallet.KindRefund || refund.Amount != 400 || refund.RefundsTxnID != debit.ID {
			t.Fatalf("bad refund: %+v", refund)
		}
		got, _ := svc.GetAccount(ctx, acc.ID)
		if got.Balance != 1000 {
			t.Fatalf("balance = %d, want 1000", got.Balance)
		}
	})
	inBothModes(t, "twice", func(t *testing.T, svc *wallet.Service) {
		ctx := context.Background()
		acc, _ := svc.CreateAccount(ctx)
		_, _ = svc.Credit(ctx, acc.ID, 1000, "")
		debit, _ := svc.Debit(ctx, acc.ID, 400, "")
		if _, err := svc.Refund(ctx, debit.ID, ""); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Refund(ctx, debit.ID, ""); !errors.Is(err, wallet.ErrAlreadyRefunded) {
			t.Fatalf("err = %v, want ErrAlreadyRefunded", err)
		}
		got, _ := svc.GetAccount(ctx, acc.ID)
		if got.Balance != 1000 {
			t.Fatalf("double refund moved money: balance = %d, want 1000", got.Balance)
		}
	})
	inBothModes(t, "of a credit", func(t *testing.T, svc *wallet.Service) {
		ctx := context.Background()
		acc, _ := svc.CreateAccount(ctx)
		credit, _ := svc.Credit(ctx, acc.ID, 1000, "")
		if _, err := svc.Refund(ctx, credit.ID, ""); !errors.Is(err, wallet.ErrNotRefundable) {
			t.Fatalf("err = %v, want ErrNotRefundable", err)
		}
	})
	inBothModes(t, "unknown txn", func(t *testing.T, svc *wallet.Service) {
		_, err := svc.Refund(context.Background(), "t-nope", "")
		if !errors.Is(err, wallet.ErrTxnNotFound) {
			t.Fatalf("err = %v, want ErrTxnNotFound", err)
		}
	})
}

// In safe mode a retried request (same Idempotency-Key) returns the
// original transaction and applies exactly once.
func TestIdempotentRetrySafeMode(t *testing.T) {
	ctx := context.Background()
	svc := newService(true)
	acc, _ := svc.CreateAccount(ctx)

	first, err := svc.Credit(ctx, acc.ID, 250, "key-abc")
	if err != nil {
		t.Fatal(err)
	}
	retry, err := svc.Credit(ctx, acc.ID, 250, "key-abc")
	if err != nil {
		t.Fatal(err)
	}
	if retry.ID != first.ID {
		t.Fatalf("retry created a new txn %s, want original %s", retry.ID, first.ID)
	}
	got, _ := svc.GetAccount(ctx, acc.ID)
	if got.Balance != 250 {
		t.Fatalf("balance = %d, want 250 (applied once)", got.Balance)
	}
}
