// Package domain declares the service interfaces shared across the monolith.
// All cross-domain calls within the monolith must go through these interfaces —
// never through HTTP. This enforces the in-process boundary at compile time.
package domain

import "context"

// ── Models ──────────────────────────────────────────────────────────────────

type User struct {
	ID    string
	Name  string
	Email string
}

type Product struct {
	ID    string
	Name  string
	Price float64
	Stock int
}

type Order struct {
	ID        string
	UserID    string
	ProductID string
	Quantity  int
	Total     float64
	Status    string
}

type Payment struct {
	ID      string
	OrderID string
	Amount  float64
	Status  string
}

type OrderCreatedEvent struct {
	EventID   string
	OrderID   string
	UserID    string
	Amount    float64
}

// ── Service interfaces ───────────────────────────────────────────────────────

// UserService is the in-process contract for the user domain.
// Implementations live in internal/user — zero HTTP involved.
type UserService interface {
	GetUser(ctx context.Context, id string) (*User, error)
	Exists(ctx context.Context, id string) (bool, error)
}

// ProductService is the in-process contract for the product domain.
type ProductService interface {
	GetProduct(ctx context.Context, id string) (*Product, error)
	ListProducts(ctx context.Context) ([]*Product, error)
}

// PaymentService is the in-process contract for the payment domain.
// The concrete implementation controls slow/cpu-heavy/failure modes via env vars.
type PaymentService interface {
	ProcessPayment(ctx context.Context, orderID string, amount float64) (*Payment, error)
}

// OrderRepository persists orders. Not a full service — checkout owns the workflow.
type OrderRepository interface {
	Create(ctx context.Context, o *Order) error
	UpdateStatus(ctx context.Context, id, status string) error
}

// EventPublisher sends domain events to Kafka.
type EventPublisher interface {
	PublishOrderCreated(evt OrderCreatedEvent) error
}
