// Package order owns order persistence.
// It does not orchestrate the checkout flow — that belongs to the checkout package.
package order

import (
	"context"
	"database/sql"

	"github.com/demo/monolith/internal/domain"
)

type Repository struct {
	db *sql.DB
}

func NewRepository(db *sql.DB) *Repository {
	return &Repository{db: db}
}

var _ domain.OrderRepository = (*Repository)(nil)

// execer returns the active *sql.Tx from ctx when CheckoutService is running
// inside a transaction (TRANSACTION_MODE=sql_tx), otherwise falls back to the
// shared pool. This single helper is all that's needed to make the repository
// participate in a transaction — no interface changes, no extra parameters.
func (r *Repository) execer(ctx context.Context) interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
} {
	if tx := domain.TxFromContext(ctx); tx != nil {
		return tx // join the active transaction started by DBTransactor.RunInTx
	}
	return r.db
}

func (r *Repository) Create(ctx context.Context, o *domain.Order) error {
	_, err := r.execer(ctx).ExecContext(ctx,
		`INSERT INTO orders (id, user_id, product_id, quantity, total, status)
		 VALUES ($1, $2, $3, $4, $5, $6)`,
		o.ID, o.UserID, o.ProductID, o.Quantity, o.Total, o.Status,
	)
	return err
}

func (r *Repository) UpdateStatus(ctx context.Context, id, status string) error {
	_, err := r.execer(ctx).ExecContext(ctx,
		`UPDATE orders SET status = $1 WHERE id = $2`, status, id)
	return err
}

func (r *Repository) GetByID(ctx context.Context, id string) (*domain.Order, error) {
	o := &domain.Order{}
	err := r.execer(ctx).QueryRowContext(ctx,
		`SELECT id, user_id, product_id, quantity, total, status FROM orders WHERE id=$1`, id,
	).Scan(&o.ID, &o.UserID, &o.ProductID, &o.Quantity, &o.Total, &o.Status)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return o, err
}
