package sim

import (
	"context"
	"errors"
	"fmt"

	"github.com/vnay92/sameseed/internal/wallet"
)

// The workload: each virtual client performs a seeded-random mix of
// credits, debits and refunds against a couple of shared accounts.
// On a timeout the client retries the SAME logical operation with the
// SAME Idempotency-Key, like any sane HTTP client. Refund targets are
// drawn from a shared pool of known debits, so two clients sometimes
// go after the same one — the user and the support agent both
// clicking "refund".

func (s *Sim) clientLoop(id int) {
	for op := 0; op < s.cfg.OpsPerClient; op++ {
		s.runOp(id, op)
	}
}

func (s *Sim) runOp(id, opIdx int) {
	ctx := context.Background()
	key := fmt.Sprintf("c%d-op%d", id, opIdx)

	kind := s.pickKind()
	if kind == wallet.KindRefund && len(s.refundables) == 0 {
		kind = wallet.KindCredit // nothing to refund yet
	}

	var (
		desc string
		do   func() (wallet.Transaction, error)
	)
	switch kind {
	case wallet.KindCredit:
		acc, amount := s.pickAccount(), s.pickAmount()
		desc = fmt.Sprintf("credit %s %+d", acc, amount)
		do = func() (wallet.Transaction, error) { return s.svc.Credit(ctx, acc, amount, key) }
	case wallet.KindDebit:
		acc, amount := s.pickAccount(), s.pickAmount()
		desc = fmt.Sprintf("debit %s -%d", acc, amount)
		do = func() (wallet.Transaction, error) { return s.svc.Debit(ctx, acc, amount, key) }
	case wallet.KindRefund:
		target := s.refundables[s.rng.Intn(len(s.refundables))]
		desc = fmt.Sprintf("refund of %s", target)
		do = func() (wallet.Transaction, error) { return s.svc.Refund(ctx, target, key) }
	}

	s.stats.Ops++
	for attempt := 1; ; attempt++ {
		s.trace("c%d: begin %s (attempt %d/%d, key=%s)", id, desc, attempt, s.cfg.MaxAttempts, key)
		txn, err := do()
		switch {
		case err == nil:
			s.stats.OK++
			if kind == wallet.KindDebit {
				s.refundables = append(s.refundables, txn.ID)
			}
			s.trace("c%d: done  %s → OK %s", id, desc, txn.ID)
			return
		case errors.Is(err, ErrTimeout):
			s.stats.TimedOut++
			if attempt >= s.cfg.MaxAttempts {
				s.stats.GaveUp++
				s.trace("c%d: done  %s → TIMEOUT ×%d, giving up (did it apply? nobody knows)", id, desc, attempt)
				return
			}
			s.trace("c%d: retry %s → timed out, retrying with same key", id, desc)
			s.pause() // client-side backoff: the world moves on meanwhile
		default:
			s.stats.Rejected++
			s.trace("c%d: done  %s → rejected: %v", id, desc, err)
			return
		}
	}
}

func (s *Sim) pickKind() wallet.Kind {
	switch r := s.rng.Float64(); {
	case r < 0.20:
		return wallet.KindCredit
	case r < 0.70:
		return wallet.KindDebit
	default:
		return wallet.KindRefund
	}
}

func (s *Sim) pickAccount() string {
	return fmt.Sprintf("acc-%d", 1+s.rng.Intn(s.cfg.Accounts))
}

func (s *Sim) pickAmount() int64 {
	return int64(100 * (1 + s.rng.Intn(5))) // 100..500 paise
}
