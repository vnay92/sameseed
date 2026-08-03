package sim

import (
	"fmt"

	"github.com/vnay92/sameseed/internal/wallet"
)

// The invariants. No oracle, no expected values — just properties that
// must hold on EVERY schedule. Each one happens to catch one of the
// planted bugs:
//
//	conservation     ← the credit lost-update (and any torn write)
//	negative-balance ← the debit check-then-act
//	double-refund    ← the refund without idempotency
type Violation struct {
	Invariant string
	Detail    string
}

func (v Violation) String() string { return v.Invariant + ": " + v.Detail }

func (s *Sim) checkInvariants() []Violation {
	accounts, txns := s.store.inner.Snapshot()
	var out []Violation

	// 1. Conservation of money: every account's balance equals the sum
	// of its ledger entries (credits − debits + refunds).
	ledger := make(map[string]int64)
	for _, txn := range txns {
		switch txn.Kind {
		case wallet.KindCredit, wallet.KindRefund:
			ledger[txn.AccountID] += txn.Amount
		case wallet.KindDebit:
			ledger[txn.AccountID] -= txn.Amount
		}
	}
	for _, acc := range accounts {
		if acc.Balance != ledger[acc.ID] {
			out = append(out, Violation{"conservation", fmt.Sprintf(
				"account %s balance=%d but its ledger sums to %d (Δ %+d paise unaccounted)",
				acc.ID, acc.Balance, ledger[acc.ID], acc.Balance-ledger[acc.ID])})
		}
	}

	// 2. No negative balances, ever.
	for _, acc := range accounts {
		if acc.Balance < 0 {
			out = append(out, Violation{"negative-balance", fmt.Sprintf(
				"account %s balance=%d", acc.ID, acc.Balance)})
		}
	}

	// 3. At most one refund per original transaction.
	refundsOf := make(map[string][]string)
	for _, txn := range txns {
		if txn.Kind == wallet.KindRefund && txn.RefundsTxnID != "" {
			refundsOf[txn.RefundsTxnID] = append(refundsOf[txn.RefundsTxnID], txn.ID)
		}
	}
	for _, txn := range txns { // iterate the ordered slice, not the map
		if ids := refundsOf[txn.ID]; len(ids) > 1 {
			out = append(out, Violation{"double-refund", fmt.Sprintf(
				"txn %s (%s %s %d) refunded %d times: %v",
				txn.ID, txn.Kind, txn.AccountID, txn.Amount, len(ids), ids)})
		}
	}
	return out
}
