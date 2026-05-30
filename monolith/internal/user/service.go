// Package user implements domain.UserService.
// All methods execute SQL queries directly — no HTTP, no network.
package user

import (
	"context"
	"database/sql"

	"github.com/demo/monolith/internal/domain"
)

// Service implements domain.UserService via direct DB calls.
type Service struct {
	db *sql.DB
}

func NewService(db *sql.DB) *Service {
	return &Service{db: db}
}

// Verify interface compliance at compile time.
var _ domain.UserService = (*Service)(nil)

func (s *Service) GetUser(ctx context.Context, id string) (*domain.User, error) {
	u := &domain.User{}
	err := s.db.QueryRowContext(ctx,
		`SELECT id, name, email FROM users WHERE id = $1`, id,
	).Scan(&u.ID, &u.Name, &u.Email)
	if err != nil {
		return nil, err
	}
	return u, nil
}

func (s *Service) Exists(ctx context.Context, id string) (bool, error) {
	var found bool
	err := s.db.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM users WHERE id = $1)`, id,
	).Scan(&found)
	return found, err
}
