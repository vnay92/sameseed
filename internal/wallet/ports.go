package wallet

import (
	"context"
	"errors"
	"time"
)

// The service talks to the outside world only through these three
// interfaces. Production wires MySQL, the wall clock and UUIDs; the
// simulator wires a simulated store, a virtual clock and a counter.
// The service cannot tell the difference — that is what makes
// deterministic simulation possible.

// Clock tells the time. The service never calls time.Now directly.
type Clock interface {
	Now() time.Time
}

// IDGen mints transaction and account IDs. The service never calls
// uuid or rand directly.
type IDGen interface {
	NewID() string
}

// Store is everything the service needs from persistence.
type Store interface {
	CreateAccount(ctx context.Context, acc Account) error
	GetAccount(ctx context.Context, id string) (Account, error)

	// Primitive writes. Each one is atomic on its own; a sequence of
	// them is not.
	SetBalance(ctx context.Context, id string, balance int64) error
	AddBalance(ctx context.Context, id string, delta int64) error
	InsertTransaction(ctx context.Context, txn Transaction) error
	GetTransaction(ctx context.Context, id string) (Transaction, error)
	MarkRefunded(ctx context.Context, txnID string) error

	// Atomic operations. One call is one database transaction, and the
	// idempotency key (if set) makes retries return the original result
	// instead of applying twice.
	ApplyCredit(ctx context.Context, txn Transaction) (Transaction, error)
	ApplyDebit(ctx context.Context, txn Transaction) (Transaction, error)
	ApplyRefund(ctx context.Context, txn Transaction) (Transaction, error)
}

// Business errors. The API layer maps these onto HTTP status codes.
var (
	ErrAccountNotFound   = errors.New("account not found")
	ErrTxnNotFound       = errors.New("transaction not found")
	ErrInvalidAmount     = errors.New("amount must be a positive number of paise")
	ErrInsufficientFunds = errors.New("insufficient funds")
	ErrNotRefundable     = errors.New("only debit transactions can be refunded")
	ErrAlreadyRefunded   = errors.New("transaction already refunded")
)
