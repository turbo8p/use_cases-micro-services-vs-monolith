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

func (r *Repository) Create(ctx context.Context, o *domain.Order) error {
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO orders (id, user_id, product_id, quantity, total, status)
		 VALUES ($1, $2, $3, $4, $5, $6)`,
		o.ID, o.UserID, o.ProductID, o.Quantity, o.Total, o.Status,
	)
	return err
}

func (r *Repository) UpdateStatus(ctx context.Context, id, status string) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE orders SET status = $1 WHERE id = $2`, status, id)
	return err
}

// GetByID is a utility used by debug/admin endpoints — not part of the checkout flow.
func (r *Repository) GetByID(ctx context.Context, id string) (*domain.Order, error) {
	o := &domain.Order{}
	err := r.db.QueryRowContext(ctx,
		`SELECT id, user_id, product_id, quantity, total, status FROM orders WHERE id=$1`, id,
	).Scan(&o.ID, &o.UserID, &o.ProductID, &o.Quantity, &o.Total, &o.Status)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return o, err
}
