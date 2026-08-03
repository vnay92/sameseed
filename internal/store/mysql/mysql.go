// Package mysql implements wallet.Store on MySQL 8. Every query is
// built with squirrel; no hand-concatenated SQL.
package mysql

import (
	"context"
	"database/sql"
	"errors"

	sq "github.com/Masterminds/squirrel"

	"github.com/vnay92/sameseed/internal/wallet"
)

var sb = sq.StatementBuilder.PlaceholderFormat(sq.Question)

// runner is satisfied by both *sql.DB and *sql.Tx, so the primitive
// helpers work inside and outside transactions.
type runner interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

type Store struct {
	db *sql.DB
}

func New(db *sql.DB) *Store {
	return &Store{db: db}
}

func (s *Store) CreateAccount(ctx context.Context, acc wallet.Account) error {
	q, args, err := sb.Insert("accounts").
		Columns("id", "balance").
		Values(acc.ID, acc.Balance).
		ToSql()
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, q, args...)
	return err
}

func (s *Store) GetAccount(ctx context.Context, id string) (wallet.Account, error) {
	return getAccount(ctx, s.db, id, false)
}

func (s *Store) SetBalance(ctx context.Context, id string, balance int64) error {
	q, args, err := sb.Update("accounts").
		Set("balance", balance).
		Where(sq.Eq{"id": id}).
		ToSql()
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, q, args...)
	return err
}

func (s *Store) AddBalance(ctx context.Context, id string, delta int64) error {
	q, args, err := sb.Update("accounts").
		Set("balance", sq.Expr("balance + ?", delta)).
		Where(sq.Eq{"id": id}).
		ToSql()
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, q, args...)
	return err
}

func (s *Store) InsertTransaction(ctx context.Context, txn wallet.Transaction) error {
	return insertTxn(ctx, s.db, txn)
}

func (s *Store) GetTransaction(ctx context.Context, id string) (wallet.Transaction, error) {
	return getTxn(ctx, s.db, sq.Eq{"id": id}, false)
}

func (s *Store) MarkRefunded(ctx context.Context, txnID string) error {
	q, args, err := sb.Update("transactions").
		Set("refunded", true).
		Where(sq.Eq{"id": txnID}).
		ToSql()
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, q, args...)
	return err
}

// ---------------------------------------------------------------------------
// Shared helpers.
// ---------------------------------------------------------------------------

var txnColumns = []string{
	"id", "account_id", "kind", "amount",
	"refunds_txn_id", "refunded", "idempotency_key", "created_at",
}

func getAccount(ctx context.Context, r runner, id string, forUpdate bool) (wallet.Account, error) {
	b := sb.Select("id", "balance").From("accounts").Where(sq.Eq{"id": id})
	if forUpdate {
		b = b.Suffix("FOR UPDATE")
	}
	q, args, err := b.ToSql()
	if err != nil {
		return wallet.Account{}, err
	}
	var acc wallet.Account
	err = r.QueryRowContext(ctx, q, args...).Scan(&acc.ID, &acc.Balance)
	if errors.Is(err, sql.ErrNoRows) {
		return wallet.Account{}, wallet.ErrAccountNotFound
	}
	return acc, err
}

func getTxn(ctx context.Context, r runner, pred any, forUpdate bool) (wallet.Transaction, error) {
	b := sb.Select(txnColumns...).From("transactions").Where(pred)
	if forUpdate {
		b = b.Suffix("FOR UPDATE")
	}
	q, args, err := b.ToSql()
	if err != nil {
		return wallet.Transaction{}, err
	}
	var (
		txn     wallet.Transaction
		refunds sql.NullString
		idemKey sql.NullString
	)
	err = r.QueryRowContext(ctx, q, args...).Scan(
		&txn.ID, &txn.AccountID, &txn.Kind, &txn.Amount,
		&refunds, &txn.Refunded, &idemKey, &txn.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return wallet.Transaction{}, wallet.ErrTxnNotFound
	}
	txn.RefundsTxnID = refunds.String
	txn.IdempotencyKey = idemKey.String
	return txn, err
}

func insertTxn(ctx context.Context, r runner, txn wallet.Transaction) error {
	q, args, err := sb.Insert("transactions").
		Columns(txnColumns...).
		Values(
			txn.ID, txn.AccountID, txn.Kind, txn.Amount,
			nullable(txn.RefundsTxnID), txn.Refunded, nullable(txn.IdempotencyKey), txn.CreatedAt,
		).
		ToSql()
	if err != nil {
		return err
	}
	_, err = r.ExecContext(ctx, q, args...)
	return err
}

func nullable(s string) sql.NullString {
	return sql.NullString{String: s, Valid: s != ""}
}
