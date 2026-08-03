// Package memory is a thread-safe in-memory implementation of
// wallet.Store, used for unit tests, local development and as the
// state inside the deterministic simulator.
package memory

import (
	"context"
	"fmt"
	"sort"
	"sync"

	"github.com/vnay92/sameseed/internal/wallet"
)

type Store struct {
	mu       sync.Mutex
	accounts map[string]wallet.Account
	txns     map[string]wallet.Transaction
	byKey    map[string]string // idempotency key → txn id
	order    []string          // txn ids in insertion order
}

func New() *Store {
	return &Store{
		accounts: make(map[string]wallet.Account),
		txns:     make(map[string]wallet.Transaction),
		byKey:    make(map[string]string),
	}
}

func (s *Store) CreateAccount(_ context.Context, acc wallet.Account) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.accounts[acc.ID]; ok {
		return fmt.Errorf("account %s already exists", acc.ID)
	}
	s.accounts[acc.ID] = acc
	return nil
}

func (s *Store) GetAccount(_ context.Context, id string) (wallet.Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	acc, ok := s.accounts[id]
	if !ok {
		return wallet.Account{}, wallet.ErrAccountNotFound
	}
	return acc, nil
}

func (s *Store) SetBalance(_ context.Context, id string, balance int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	acc, ok := s.accounts[id]
	if !ok {
		return wallet.ErrAccountNotFound
	}
	acc.Balance = balance
	s.accounts[id] = acc
	return nil
}

func (s *Store) AddBalance(_ context.Context, id string, delta int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	acc, ok := s.accounts[id]
	if !ok {
		return wallet.ErrAccountNotFound
	}
	acc.Balance += delta
	s.accounts[id] = acc
	return nil
}

func (s *Store) InsertTransaction(_ context.Context, txn wallet.Transaction) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.insertLocked(txn)
}

func (s *Store) GetTransaction(_ context.Context, id string) (wallet.Transaction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	txn, ok := s.txns[id]
	if !ok {
		return wallet.Transaction{}, wallet.ErrTxnNotFound
	}
	return txn, nil
}

func (s *Store) MarkRefunded(_ context.Context, txnID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	txn, ok := s.txns[txnID]
	if !ok {
		return wallet.ErrTxnNotFound
	}
	txn.Refunded = true
	s.txns[txnID] = txn
	return nil
}

// ---------------------------------------------------------------------------
// Atomic operations: everything below happens under one lock hold,
// mirroring one SQL transaction in the MySQL store.
// ---------------------------------------------------------------------------

func (s *Store) ApplyCredit(_ context.Context, txn wallet.Transaction) (wallet.Transaction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if orig, ok := s.byIdempotencyKeyLocked(txn.IdempotencyKey); ok {
		return orig, nil
	}
	acc, ok := s.accounts[txn.AccountID]
	if !ok {
		return wallet.Transaction{}, wallet.ErrAccountNotFound
	}
	acc.Balance += txn.Amount
	s.accounts[txn.AccountID] = acc
	if err := s.insertLocked(txn); err != nil {
		return wallet.Transaction{}, err
	}
	return txn, nil
}

func (s *Store) ApplyDebit(_ context.Context, txn wallet.Transaction) (wallet.Transaction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if orig, ok := s.byIdempotencyKeyLocked(txn.IdempotencyKey); ok {
		return orig, nil
	}
	acc, ok := s.accounts[txn.AccountID]
	if !ok {
		return wallet.Transaction{}, wallet.ErrAccountNotFound
	}
	if acc.Balance < txn.Amount {
		return wallet.Transaction{}, wallet.ErrInsufficientFunds
	}
	acc.Balance -= txn.Amount
	s.accounts[txn.AccountID] = acc
	if err := s.insertLocked(txn); err != nil {
		return wallet.Transaction{}, err
	}
	return txn, nil
}

func (s *Store) ApplyRefund(_ context.Context, txn wallet.Transaction) (wallet.Transaction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if orig, ok := s.byIdempotencyKeyLocked(txn.IdempotencyKey); ok {
		return orig, nil
	}
	orig, ok := s.txns[txn.RefundsTxnID]
	if !ok {
		return wallet.Transaction{}, wallet.ErrTxnNotFound
	}
	if orig.Kind != wallet.KindDebit {
		return wallet.Transaction{}, wallet.ErrNotRefundable
	}
	if orig.Refunded {
		return wallet.Transaction{}, wallet.ErrAlreadyRefunded
	}

	orig.Refunded = true
	s.txns[orig.ID] = orig

	acc := s.accounts[orig.AccountID]
	acc.Balance += orig.Amount
	s.accounts[orig.AccountID] = acc

	txn.AccountID = orig.AccountID
	txn.Amount = orig.Amount
	if err := s.insertLocked(txn); err != nil {
		return wallet.Transaction{}, err
	}
	return txn, nil
}

func (s *Store) insertLocked(txn wallet.Transaction) error {
	if _, ok := s.txns[txn.ID]; ok {
		return fmt.Errorf("transaction %s already exists", txn.ID)
	}
	if txn.IdempotencyKey != "" {
		if _, ok := s.byKey[txn.IdempotencyKey]; ok {
			return fmt.Errorf("idempotency key %q already used", txn.IdempotencyKey)
		}
		s.byKey[txn.IdempotencyKey] = txn.ID
	}
	s.txns[txn.ID] = txn
	s.order = append(s.order, txn.ID)
	return nil
}

func (s *Store) byIdempotencyKeyLocked(key string) (wallet.Transaction, bool) {
	if key == "" {
		return wallet.Transaction{}, false
	}
	id, ok := s.byKey[key]
	if !ok {
		return wallet.Transaction{}, false
	}
	return s.txns[id], true
}

// Snapshot returns a deterministic copy of the whole store: accounts
// sorted by ID, transactions in insertion order. The simulator's
// invariant checker reads state through this.
func (s *Store) Snapshot() ([]wallet.Account, []wallet.Transaction) {
	s.mu.Lock()
	defer s.mu.Unlock()
	accounts := make([]wallet.Account, 0, len(s.accounts))
	for _, acc := range s.accounts {
		accounts = append(accounts, acc)
	}
	sort.Slice(accounts, func(i, j int) bool { return accounts[i].ID < accounts[j].ID })
	txns := make([]wallet.Transaction, 0, len(s.order))
	for _, id := range s.order {
		txns = append(txns, s.txns[id])
	}
	return accounts, txns
}
