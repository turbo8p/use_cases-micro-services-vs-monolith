// Package domain declares the service interfaces shared across the monolith.
// All cross-domain calls within the monolith must go through these interfaces —
// never through HTTP. This enforces the in-process boundary at compile time.
package domain

import (
	"context"
	"database/sql"
)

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

// ── Transaction support ──────────────────────────────────────────────────────
//
// The monolith can share a single *sql.Tx across all domain services because
// they run in the same process sharing the same *sql.DB pool.
// This is physically impossible in microservices — each service has its own pool.

// txKey is an unexported context key for an active *sql.Tx.
// Using a typed private key prevents collisions with other packages.
type txKey struct{}

// TxFromContext returns the active *sql.Tx injected by RunInTx, or nil when
// no transaction is in progress. Domain services call this to join an active tx.
func TxFromContext(ctx context.Context) *sql.Tx {
	tx, _ := ctx.Value(txKey{}).(*sql.Tx)
	return tx
}

// ContextWithTx returns a child context carrying tx.
// Only Transactor.RunInTx should call this.
func ContextWithTx(ctx context.Context, tx *sql.Tx) context.Context {
	return context.WithValue(ctx, txKey{}, tx)
}

// Transactor begins a database transaction, executes fn inside it, then
// commits on success or rolls back on any error returned by fn.
//
// Usage in CheckoutService (TRANSACTION_MODE=sql_tx):
//
//	err = s.transactor.RunInTx(ctx, func(txCtx context.Context) error {
//	    if err := s.orders.Create(txCtx, order); err != nil { return err }
//	    if _, err := s.payments.ProcessPayment(txCtx, ...); err != nil { return err }
//	    return s.orders.UpdateStatus(txCtx, order.ID, "paid")
//	})
//
// All three DB writes share one BEGIN/COMMIT — if payment fails, the order
// INSERT is rolled back automatically. Zero orphaned rows.
//
// Contrast with the microservices Saga in order-service/orchestrator.go:
// the same logical guarantee requires ~150 lines + a saga_log table.
type Transactor interface {
	RunInTx(ctx context.Context, fn func(txCtx context.Context) error) error
}
