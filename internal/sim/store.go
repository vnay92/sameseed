package sim

import (
	"context"
	"fmt"

	"github.com/vnay92/sameseed/internal/store/memory"
	"github.com/vnay92/sameseed/internal/wallet"
)

// SimStore implements wallet.Store by wrapping the real in-memory
// store with the simulated network: every call yields at least once
// (that is where interleavings come from), and the PRNG occasionally
// eats the request (op not applied) or the response (op APPLIED, but
// the caller still sees a timeout — hello, retries).
type SimStore struct {
	sim   *Sim
	inner *memory.Store
}

// call choreographs one store call: request travel, faults, apply,
// response. desc() renders the result for the trace.
func call[T any](st *SimStore, op string, apply func() (T, string, error)) (T, error) {
	var zero T
	s := st.sim
	who := fmt.Sprintf("c%d", s.cur.id)

	s.pause() // request travels — somebody else may run now
	if s.rng.Float64() < s.cfg.ExtraLatency {
		s.trace("%s: net  %s delayed in flight", who, op)
		s.pause()
	}
	if s.rng.Float64() < s.cfg.RequestLoss {
		s.stats.RequestsLost++
		s.trace("%s: FAULT request lost — %s NOT applied; caller will time out", who, op)
		s.pause() // the caller sits waiting for a response that never comes
		return zero, ErrTimeout
	}

	res, desc, err := apply()
	switch {
	case err != nil:
		s.trace("%s: store %s → %v", who, op, err)
	case desc != "":
		s.trace("%s: store %s → %s", who, op, desc)
	default:
		s.trace("%s: store %s", who, op)
	}

	if s.rng.Float64() < s.cfg.ResponseLoss {
		s.stats.ResponsesLost++
		s.trace("%s: FAULT response lost — %s WAS applied; caller will time out", who, op)
		s.pause()
		return zero, ErrTimeout
	}
	return res, err
}

func none(err error) (struct{}, string, error) { return struct{}{}, "", err }

func (st *SimStore) CreateAccount(ctx context.Context, acc wallet.Account) error {
	_, err := call(st, fmt.Sprintf("CreateAccount(%s)", acc.ID), func() (struct{}, string, error) {
		return none(st.inner.CreateAccount(ctx, acc))
	})
	return err
}

func (st *SimStore) GetAccount(ctx context.Context, id string) (wallet.Account, error) {
	return call(st, fmt.Sprintf("GetAccount(%s)", id), func() (wallet.Account, string, error) {
		acc, err := st.inner.GetAccount(ctx, id)
		return acc, fmt.Sprintf("balance=%d", acc.Balance), err
	})
}

func (st *SimStore) SetBalance(ctx context.Context, id string, balance int64) error {
	_, err := call(st, fmt.Sprintf("SetBalance(%s → %d)", id, balance), func() (struct{}, string, error) {
		return none(st.inner.SetBalance(ctx, id, balance))
	})
	return err
}

func (st *SimStore) AddBalance(ctx context.Context, id string, delta int64) error {
	_, err := call(st, fmt.Sprintf("AddBalance(%s, %+d)", id, delta), func() (struct{}, string, error) {
		return none(st.inner.AddBalance(ctx, id, delta))
	})
	return err
}

func (st *SimStore) InsertTransaction(ctx context.Context, txn wallet.Transaction) error {
	op := fmt.Sprintf("InsertTransaction(%s %s %s %d)", txn.ID, txn.Kind, txn.AccountID, txn.Amount)
	_, err := call(st, op, func() (struct{}, string, error) {
		return none(st.inner.InsertTransaction(ctx, txn))
	})
	return err
}

func (st *SimStore) GetTransaction(ctx context.Context, id string) (wallet.Transaction, error) {
	return call(st, fmt.Sprintf("GetTransaction(%s)", id), func() (wallet.Transaction, string, error) {
		txn, err := st.inner.GetTransaction(ctx, id)
		return txn, fmt.Sprintf("%s %s %d refunded=%v", txn.Kind, txn.AccountID, txn.Amount, txn.Refunded), err
	})
}

func (st *SimStore) MarkRefunded(ctx context.Context, txnID string) error {
	_, err := call(st, fmt.Sprintf("MarkRefunded(%s)", txnID), func() (struct{}, string, error) {
		return none(st.inner.MarkRefunded(ctx, txnID))
	})
	return err
}

func (st *SimStore) ApplyCredit(ctx context.Context, txn wallet.Transaction) (wallet.Transaction, error) {
	op := fmt.Sprintf("ApplyCredit(%s %+d key=%s)", txn.AccountID, txn.Amount, txn.IdempotencyKey)
	return call(st, op, func() (wallet.Transaction, string, error) {
		applied, err := st.inner.ApplyCredit(ctx, txn)
		return applied, appliedDesc(txn, applied), err
	})
}

func (st *SimStore) ApplyDebit(ctx context.Context, txn wallet.Transaction) (wallet.Transaction, error) {
	op := fmt.Sprintf("ApplyDebit(%s -%d key=%s)", txn.AccountID, txn.Amount, txn.IdempotencyKey)
	return call(st, op, func() (wallet.Transaction, string, error) {
		applied, err := st.inner.ApplyDebit(ctx, txn)
		return applied, appliedDesc(txn, applied), err
	})
}

func (st *SimStore) ApplyRefund(ctx context.Context, txn wallet.Transaction) (wallet.Transaction, error) {
	op := fmt.Sprintf("ApplyRefund(of %s key=%s)", txn.RefundsTxnID, txn.IdempotencyKey)
	return call(st, op, func() (wallet.Transaction, string, error) {
		applied, err := st.inner.ApplyRefund(ctx, txn)
		return applied, appliedDesc(txn, applied), err
	})
}

func appliedDesc(sent, applied wallet.Transaction) string {
	if applied.ID != "" && applied.ID != sent.ID {
		return fmt.Sprintf("%s (idempotent replay, not re-applied)", applied.ID)
	}
	return applied.ID
}
