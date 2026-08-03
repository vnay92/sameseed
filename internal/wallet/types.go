package wallet

import "time"

// All amounts are integer paise (₹1.00 == 100 paise). Never floats.

// Account is a wallet account.
type Account struct {
	ID      string `json:"id"`
	Balance int64  `json:"balance"`
}

// Kind is the type of a ledger entry.
type Kind string

const (
	KindCredit Kind = "credit"
	KindDebit  Kind = "debit"
	KindRefund Kind = "refund"
)

// Transaction is one ledger entry. A refund entry points back at the
// debit it refunds via RefundsTxnID.
type Transaction struct {
	ID             string    `json:"id"`
	AccountID      string    `json:"account_id"`
	Kind           Kind      `json:"kind"`
	Amount         int64     `json:"amount"`
	RefundsTxnID   string    `json:"refunds_txn_id,omitempty"`
	Refunded       bool      `json:"refunded"`
	IdempotencyKey string    `json:"-"`
	CreatedAt      time.Time `json:"created_at"`
}
