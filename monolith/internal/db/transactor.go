package db

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/demo/monolith/internal/domain"
)

// DBTransactor implements domain.Transactor using *sql.DB.
//
// This is the monolith's answer to distributed transactions.
// Because all domain services share the same *sql.DB pool (single process),
// a *sql.Tx can span order.Repository.Create AND payment.Service.ProcessPayment
// within a single BEGIN...COMMIT — guaranteed ACID atomicity.
//
// The microservices equivalent (order-service/orchestrator.go) requires
// ~10x more code and still can't provide the same guarantee.
type DBTransactor struct {
	db *sql.DB
}

func NewTransactor(db *sql.DB) *DBTransactor {
	return &DBTransactor{db: db}
}

var _ domain.Transactor = (*DBTransactor)(nil)

func (t *DBTransactor) RunInTx(ctx context.Context, fn func(context.Context) error) error {
	tx, err := t.db.BeginTx(ctx, nil) // default isolation: READ COMMITTED on Postgres
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}

	txCtx := domain.ContextWithTx(ctx, tx)

	if err := fn(txCtx); err != nil {
		// Best-effort rollback. If the request context was cancelled, the driver
		// may have already aborted the connection — Rollback() will return an error
		// in that case, which we intentionally discard. The original fn() error is
		// the one callers care about.
		_ = tx.Rollback()
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	return nil
}
