package wallet

import (
	"context"
	"os"
)

// Service implements the wallet's business logic. It is plain
// sequential code: no goroutines, no sleeps, no direct IO — every
// effect goes through the Store/Clock/IDGen ports.
type Service struct {
	store Store
	clock Clock
	ids   IDGen
	safe  bool
}

// New builds a Service, reading WALLET_SAFE at construction:
// unset/0 → the original code paths, 1 → the atomic + idempotent
// paths. The HTTP API is identical in both modes.
func New(store Store, clock Clock, ids IDGen) *Service {
	return NewWithMode(store, clock, ids, os.Getenv("WALLET_SAFE") == "1")
}

// NewWithMode is New with the mode made explicit, for tests and the
// simulator.
func NewWithMode(store Store, clock Clock, ids IDGen, safe bool) *Service {
	return &Service{store: store, clock: clock, ids: ids, safe: safe}
}

// Safe reports which mode the service was built in.
func (s *Service) Safe() bool { return s.safe }

func (s *Service) CreateAccount(ctx context.Context) (Account, error) {
	acc := Account{ID: "acc-" + s.ids.NewID(), Balance: 0}
	if err := s.store.CreateAccount(ctx, acc); err != nil {
		return Account{}, err
	}
	return acc, nil
}

func (s *Service) GetAccount(ctx context.Context, id string) (Account, error) {
	return s.store.GetAccount(ctx, id)
}

func (s *Service) Credit(ctx context.Context, accountID string, amount int64, idemKey string) (Transaction, error) {
	if amount <= 0 {
		return Transaction{}, ErrInvalidAmount
	}
	if s.safe {
		return s.creditSafe(ctx, accountID, amount, idemKey)
	}
	return s.creditUnsafe(ctx, accountID, amount, idemKey)
}

func (s *Service) Debit(ctx context.Context, accountID string, amount int64, idemKey string) (Transaction, error) {
	if amount <= 0 {
		return Transaction{}, ErrInvalidAmount
	}
	if s.safe {
		return s.debitSafe(ctx, accountID, amount, idemKey)
	}
	return s.debitUnsafe(ctx, accountID, amount, idemKey)
}

// Refund reverses a debit transaction, returning the money to the
// account the debit came from.
func (s *Service) Refund(ctx context.Context, txnID string, idemKey string) (Transaction, error) {
	if s.safe {
		return s.refundSafe(ctx, txnID, idemKey)
	}
	return s.refundUnsafe(ctx, txnID, idemKey)
}

// ---------------------------------------------------------------------------
// The original paths.
// ---------------------------------------------------------------------------

// creditUnsafe adds money to an account and records the ledger entry.
func (s *Service) creditUnsafe(ctx context.Context, accountID string, amount int64, _ string) (Transaction, error) {
	acc, err := s.store.GetAccount(ctx, accountID)
	if err != nil {
		return Transaction{}, err
	}

	if err := s.store.SetBalance(ctx, accountID, acc.Balance+amount); err != nil {
		return Transaction{}, err
	}

	txn := Transaction{
		ID:        s.ids.NewID(),
		AccountID: accountID,
		Kind:      KindCredit,
		Amount:    amount,
		CreatedAt: s.clock.Now(),
	}
	if err := s.store.InsertTransaction(ctx, txn); err != nil {
		return Transaction{}, err
	}
	return txn, nil
}

// debitUnsafe takes money out of an account, never past zero.
func (s *Service) debitUnsafe(ctx context.Context, accountID string, amount int64, _ string) (Transaction, error) {
	acc, err := s.store.GetAccount(ctx, accountID)
	if err != nil {
		return Transaction{}, err
	}
	if acc.Balance < amount {
		return Transaction{}, ErrInsufficientFunds
	}

	// AddBalance is atomic in the store, so concurrent debits can't
	// clobber each other's writes.
	if err := s.store.AddBalance(ctx, accountID, -amount); err != nil {
		return Transaction{}, err
	}

	txn := Transaction{
		ID:        s.ids.NewID(),
		AccountID: accountID,
		Kind:      KindDebit,
		Amount:    amount,
		CreatedAt: s.clock.Now(),
	}
	if err := s.store.InsertTransaction(ctx, txn); err != nil {
		return Transaction{}, err
	}
	return txn, nil
}

// refundUnsafe reverses a debit: put the money back, record the refund,
// mark the original so it can't be refunded again.
func (s *Service) refundUnsafe(ctx context.Context, txnID string, _ string) (Transaction, error) {
	orig, err := s.store.GetTransaction(ctx, txnID)
	if err != nil {
		return Transaction{}, err
	}
	if orig.Kind != KindDebit {
		return Transaction{}, ErrNotRefundable
	}
	if orig.Refunded {
		return Transaction{}, ErrAlreadyRefunded
	}

	if err := s.store.AddBalance(ctx, orig.AccountID, orig.Amount); err != nil {
		return Transaction{}, err
	}

	refund := Transaction{
		ID:           s.ids.NewID(),
		AccountID:    orig.AccountID,
		Kind:         KindRefund,
		Amount:       orig.Amount,
		RefundsTxnID: orig.ID,
		CreatedAt:    s.clock.Now(),
	}
	if err := s.store.InsertTransaction(ctx, refund); err != nil {
		return Transaction{}, err
	}

	if err := s.store.MarkRefunded(ctx, orig.ID); err != nil {
		return Transaction{}, err
	}
	return refund, nil
}

// ---------------------------------------------------------------------------
// The fixed paths: each operation is ONE atomic store call, and the
// idempotency key turns a retried request into the original result
// instead of a second application.
// ---------------------------------------------------------------------------

func (s *Service) creditSafe(ctx context.Context, accountID string, amount int64, idemKey string) (Transaction, error) {
	return s.store.ApplyCredit(ctx, Transaction{
		ID:             s.ids.NewID(),
		AccountID:      accountID,
		Kind:           KindCredit,
		Amount:         amount,
		IdempotencyKey: idemKey,
		CreatedAt:      s.clock.Now(),
	})
}

func (s *Service) debitSafe(ctx context.Context, accountID string, amount int64, idemKey string) (Transaction, error) {
	// The balance check happens inside the store transaction
	// (UPDATE … WHERE balance >= amount), so no interleaving can
	// slip between check and act.
	return s.store.ApplyDebit(ctx, Transaction{
		ID:             s.ids.NewID(),
		AccountID:      accountID,
		Kind:           KindDebit,
		Amount:         amount,
		IdempotencyKey: idemKey,
		CreatedAt:      s.clock.Now(),
	})
}

func (s *Service) refundSafe(ctx context.Context, txnID string, idemKey string) (Transaction, error) {
	// The store flips the refunded flag, credits the money back and
	// inserts the refund row in one transaction; the flag flip is
	// conditional (WHERE refunded = 0), so a second refund loses.
	return s.store.ApplyRefund(ctx, Transaction{
		ID:             s.ids.NewID(),
		Kind:           KindRefund,
		RefundsTxnID:   txnID,
		IdempotencyKey: idemKey,
		CreatedAt:      s.clock.Now(),
	})
}
