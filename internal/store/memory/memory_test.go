package memory

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/vnay92/sameseed/internal/wallet"
)

// The store itself is thread-safe: hammer it from many goroutines and
// nothing is lost. (Run with -race: still green. The wallet's bugs are
// not in here — they are logical races *between* store calls.)
func TestConcurrentAddBalanceIsSafe(t *testing.T) {
	ctx := context.Background()
	s := New()
	if err := s.CreateAccount(ctx, wallet.Account{ID: "acc-1"}); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.AddBalance(ctx, "acc-1", 7); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()

	acc, err := s.GetAccount(ctx, "acc-1")
	if err != nil {
		t.Fatal(err)
	}
	if acc.Balance != 700 {
		t.Fatalf("balance = %d, want 700", acc.Balance)
	}
}

func TestConcurrentApplyCreditIsSafe(t *testing.T) {
	ctx := context.Background()
	s := New()
	if err := s.CreateAccount(ctx, wallet.Account{ID: "acc-1"}); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, err := s.ApplyCredit(ctx, wallet.Transaction{
				ID: string(rune('a'+n%26)) + string(rune('a'+n/26)), AccountID: "acc-1",
				Kind: wallet.KindCredit, Amount: 10,
			})
			if err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()

	acc, _ := s.GetAccount(ctx, "acc-1")
	if acc.Balance != 500 {
		t.Fatalf("balance = %d, want 500", acc.Balance)
	}
	_, txns := s.Snapshot()
	if len(txns) != 50 {
		t.Fatalf("ledger has %d entries, want 50", len(txns))
	}
}

func TestApplyDebitInsufficient(t *testing.T) {
	ctx := context.Background()
	s := New()
	_ = s.CreateAccount(ctx, wallet.Account{ID: "acc-1", Balance: 100})
	_, err := s.ApplyDebit(ctx, wallet.Transaction{ID: "t1", AccountID: "acc-1", Kind: wallet.KindDebit, Amount: 200})
	if !errors.Is(err, wallet.ErrInsufficientFunds) {
		t.Fatalf("err = %v, want ErrInsufficientFunds", err)
	}
	acc, _ := s.GetAccount(ctx, "acc-1")
	if acc.Balance != 100 {
		t.Fatalf("balance changed on failed debit: %d", acc.Balance)
	}
}

func TestApplyIdempotency(t *testing.T) {
	ctx := context.Background()
	s := New()
	_ = s.CreateAccount(ctx, wallet.Account{ID: "acc-1"})

	first, err := s.ApplyCredit(ctx, wallet.Transaction{
		ID: "t1", AccountID: "acc-1", Kind: wallet.KindCredit, Amount: 300, IdempotencyKey: "k1",
	})
	if err != nil {
		t.Fatal(err)
	}
	// A retry carries the same key but a fresh txn ID; it must return
	// the original and must not re-apply.
	second, err := s.ApplyCredit(ctx, wallet.Transaction{
		ID: "t2", AccountID: "acc-1", Kind: wallet.KindCredit, Amount: 300, IdempotencyKey: "k1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if second.ID != first.ID {
		t.Fatalf("retry returned %s, want original %s", second.ID, first.ID)
	}
	acc, _ := s.GetAccount(ctx, "acc-1")
	if acc.Balance != 300 {
		t.Fatalf("balance = %d, want 300 (applied once)", acc.Balance)
	}
}

func TestApplyRefundOnlyOnce(t *testing.T) {
	ctx := context.Background()
	s := New()
	_ = s.CreateAccount(ctx, wallet.Account{ID: "acc-1", Balance: 500})
	_, _ = s.ApplyDebit(ctx, wallet.Transaction{ID: "d1", AccountID: "acc-1", Kind: wallet.KindDebit, Amount: 200})

	if _, err := s.ApplyRefund(ctx, wallet.Transaction{ID: "r1", Kind: wallet.KindRefund, RefundsTxnID: "d1"}); err != nil {
		t.Fatal(err)
	}
	_, err := s.ApplyRefund(ctx, wallet.Transaction{ID: "r2", Kind: wallet.KindRefund, RefundsTxnID: "d1"})
	if !errors.Is(err, wallet.ErrAlreadyRefunded) {
		t.Fatalf("err = %v, want ErrAlreadyRefunded", err)
	}
	acc, _ := s.GetAccount(ctx, "acc-1")
	if acc.Balance != 500 {
		t.Fatalf("balance = %d, want 500", acc.Balance)
	}
}
