// Package product implements domain.ProductService.
//
// Cache note: GetProduct and ListProducts use a short-lived in-process cache
// (TTL=5s) to avoid hitting the DB on every checkout request.
// This is ONLY possible in the monolith — all requests share the same process
// memory, so one cache entry serves all concurrent requests.
//
// In microservices each pod has its own memory; a shared cache requires
// Redis or Memcached (extra infrastructure, extra network hop).
// This is a legitimate monolith advantage that the benchmark makes visible.
package product

import (
	"context"
	"database/sql"
	"sync"
	"time"

	"github.com/demo/monolith/internal/domain"
)

type cachedProduct struct {
	p       *domain.Product
	expires time.Time
}

type Service struct {
	db *sql.DB

	mu        sync.RWMutex
	cache     map[string]cachedProduct // keyed by product ID
	listCache struct {
		items   []*domain.Product
		expires time.Time
	}
}

const cacheTTL = 5 * time.Second

func NewService(db *sql.DB) *Service {
	return &Service{
		db:    db,
		cache: make(map[string]cachedProduct),
	}
}

var _ domain.ProductService = (*Service)(nil)

func (s *Service) GetProduct(ctx context.Context, id string) (*domain.Product, error) {
	// Fast path: read from cache (RLock — multiple goroutines can read simultaneously)
	s.mu.RLock()
	if entry, ok := s.cache[id]; ok && time.Now().Before(entry.expires) {
		s.mu.RUnlock()
		return entry.p, nil
	}
	s.mu.RUnlock()

	// Slow path: query DB
	p := &domain.Product{}
	err := s.db.QueryRowContext(ctx,
		`SELECT id, name, price, stock FROM products WHERE id = $1`, id,
	).Scan(&p.ID, &p.Name, &p.Price, &p.Stock)
	if err != nil {
		return nil, err
	}

	// Populate cache
	s.mu.Lock()
	s.cache[id] = cachedProduct{p: p, expires: time.Now().Add(cacheTTL)}
	s.mu.Unlock()

	return p, nil
}

func (s *Service) ListProducts(ctx context.Context) ([]*domain.Product, error) {
	// Fast path
	s.mu.RLock()
	if s.listCache.items != nil && time.Now().Before(s.listCache.expires) {
		out := s.listCache.items
		s.mu.RUnlock()
		return out, nil
	}
	s.mu.RUnlock()

	// Slow path
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, price, stock FROM products ORDER BY name LIMIT 50`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*domain.Product
	for rows.Next() {
		p := &domain.Product{}
		if err := rows.Scan(&p.ID, &p.Name, &p.Price, &p.Stock); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	s.mu.Lock()
	s.listCache.items = out
	s.listCache.expires = time.Now().Add(cacheTTL)
	s.mu.Unlock()

	return out, nil
}
