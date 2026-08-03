package mysql

import (
	"context"
	"database/sql"
	"errors"

	sq "github.com/Masterminds/squirrel"
	driver "github.com/go-sql-driver/mysql"

	"github.com/vnay92/sameseed/internal/wallet"
)

// The safe operations. Each is ONE SQL transaction:
//
//   - the row being changed is locked with SELECT … FOR UPDATE,
//   - preconditions are enforced by conditional UPDATEs
//     (WHERE balance >= ?, WHERE refunded = 0) checked via RowsAffected,
//   - the idempotency key is looked up first, so a retried request
//     returns the original result instead of applying twice; the UNIQUE
//     index on idempotency_key backstops concurrent retries.

func (s *Store) ApplyCredit(ctx context.Context, txn wallet.Transaction) (wallet.Transaction, error) {
	return s.atomically(ctx, txn.IdempotencyKey, func(tx *sql.Tx) (wallet.Transaction, error) {
		if _, err := getAccount(ctx, tx, txn.AccountID, true); err != nil {
			return wallet.Transaction{}, err
		}
		q, args, err := sb.Update("accounts").
			Set("balance", sq.Expr("balance + ?", txn.Amount)).
			Where(sq.Eq{"id": txn.AccountID}).
			ToSql()
		if err != nil {
			return wallet.Transaction{}, err
		}
		if _, err := tx.ExecContext(ctx, q, args...); err != nil {
			return wallet.Transaction{}, err
		}
		return txn, insertTxn(ctx, tx, txn)
	})
}

func (s *Store) ApplyDebit(ctx context.Context, txn wallet.Transaction) (wallet.Transaction, error) {
	return s.atomically(ctx, txn.IdempotencyKey, func(tx *sql.Tx) (wallet.Transaction, error) {
		if _, err := getAccount(ctx, tx, txn.AccountID, true); err != nil {
			return wallet.Transaction{}, err
		}
		// The balance check and the subtraction are one statement: no
		// interleaving can run between "check" and "act".
		q, args, err := sb.Update("accounts").
			Set("balance", sq.Expr("balance - ?", txn.Amount)).
			Where(sq.And{sq.Eq{"id": txn.AccountID}, sq.GtOrEq{"balance": txn.Amount}}).
			ToSql()
		if err != nil {
			return wallet.Transaction{}, err
		}
		res, err := tx.ExecContext(ctx, q, args...)
		if err != nil {
			return wallet.Transaction{}, err
		}
		if n, err := res.RowsAffected(); err != nil {
			return wallet.Transaction{}, err
		} else if n == 0 {
			return wallet.Transaction{}, wallet.ErrInsufficientFunds
		}
		return txn, insertTxn(ctx, tx, txn)
	})
}

func (s *Store) ApplyRefund(ctx context.Context, txn wallet.Transaction) (wallet.Transaction, error) {
	return s.atomically(ctx, txn.IdempotencyKey, func(tx *sql.Tx) (wallet.Transaction, error) {
		orig, err := getTxn(ctx, tx, sq.Eq{"id": txn.RefundsTxnID}, true)
		if err != nil {
			return wallet.Transaction{}, err
		}
		if orig.Kind != wallet.KindDebit {
			return wallet.Transaction{}, wallet.ErrNotRefundable
		}
		// Flip the flag only if it is still down; a concurrent or
		// repeated refund sees RowsAffected == 0 and loses.
		q, args, err := sb.Update("transactions").
			Set("refunded", true).
			Where(sq.And{sq.Eq{"id": orig.ID}, sq.Eq{"refunded": false}}).
			ToSql()
		if err != nil {
			return wallet.Transaction{}, err
		}
		res, err := tx.ExecContext(ctx, q, args...)
		if err != nil {
			return wallet.Transaction{}, err
		}
		if n, err := res.RowsAffected(); err != nil {
			return wallet.Transaction{}, err
		} else if n == 0 {
			return wallet.Transaction{}, wallet.ErrAlreadyRefunded
		}
		q, args, err = sb.Update("accounts").
			Set("balance", sq.Expr("balance + ?", orig.Amount)).
			Where(sq.Eq{"id": orig.AccountID}).
			ToSql()
		if err != nil {
			return wallet.Transaction{}, err
		}
		if _, err := tx.ExecContext(ctx, q, args...); err != nil {
			return wallet.Transaction{}, err
		}
		txn.AccountID = orig.AccountID
		txn.Amount = orig.Amount
		return txn, insertTxn(ctx, tx, txn)
	})
}

// atomically wraps fn in a transaction with idempotency-key
// bracketing: if the key has been seen, return the original row; if a
// concurrent request with the same key wins the race, the UNIQUE index
// fires and we hand back the winner's row.
func (s *Store) atomically(ctx context.Context, idemKey string, fn func(tx *sql.Tx) (wallet.Transaction, error)) (wallet.Transaction, error) {
	if idemKey != "" {
		orig, err := getTxn(ctx, s.db, sq.Eq{"idempotency_key": idemKey}, false)
		if err == nil {
			return orig, nil
		}
		if !errors.Is(err, wallet.ErrTxnNotFound) {
			return wallet.Transaction{}, err
		}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return wallet.Transaction{}, err
	}
	applied, err := fn(tx)
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		_ = tx.Rollback()
		if isDuplicateKey(err) && idemKey != "" {
			return getTxn(ctx, s.db, sq.Eq{"idempotency_key": idemKey}, false)
		}
		return wallet.Transaction{}, err
	}
	return applied, nil
}

func isDuplicateKey(err error) bool {
	var me *driver.MySQLError
	return errors.As(err, &me) && me.Number == 1062
}
