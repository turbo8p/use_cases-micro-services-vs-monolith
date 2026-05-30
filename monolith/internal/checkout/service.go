// Package checkout orchestrates the checkout flow using in-process function calls.
//
// ALL cross-domain calls here are Go method calls — zero HTTP, zero network.
// This is the critical difference from the microservices version, where each
// arrow below would become an HTTP or gRPC round-trip:
//
//	CheckoutService.Checkout()
//	  → users.Exists()           ← function call (~nanoseconds)
//	  → products.GetProduct()    ← function call (~nanoseconds)
//	  → orders.Create()          ← DB write (shared pool)
//	  → payments.ProcessPayment() ← function call (may be slow/cpu-heavy by design)
//	  → orders.UpdateStatus()    ← DB write
//	  → events.PublishOrderCreated() ← Kafka write
package checkout

import (
	"context"
	"fmt"

	"github.com/demo/monolith/internal/domain"
	"github.com/google/uuid"
)

type Request struct {
	UserID    string
	ProductID string
	Quantity  int
}

type Response struct {
	OrderID   string
	PaymentID string
	Total     float64
	Status    string
}

// Service performs checkout via direct in-process calls to domain services.
// It has no knowledge of HTTP or network — that belongs to the handler layer.
type Service struct {
	users    domain.UserService
	products domain.ProductService
	payments domain.PaymentService
	orders   domain.OrderRepository
	events   domain.EventPublisher
}

func NewService(
	users domain.UserService,
	products domain.ProductService,
	payments domain.PaymentService,
	orders domain.OrderRepository,
	events domain.EventPublisher,
) *Service {
	return &Service{
		users:    users,
		products: products,
		payments: payments,
		orders:   orders,
		events:   events,
	}
}

// Checkout is the monolith checkout flow. Every step is an in-process call.
// The entire operation runs inside a single goroutine on a single machine.
//
// Consequences (demonstrated by experiments):
//   - No serialization overhead between steps
//   - Payment CPU spike degrades the same scheduler pool as /products
//   - Payment slow-query holds DB connection from the SHARED pool
//   - Payment panic kills the whole process (blast radius = full service)
func (s *Service) Checkout(ctx context.Context, req Request) (*Response, error) {
	if req.Quantity <= 0 {
		req.Quantity = 1
	}

	// Step 1: Validate user — in-process call to user.Service
	exists, err := s.users.Exists(ctx, req.UserID)
	if err != nil {
		return nil, fmt.Errorf("user lookup: %w", err)
	}
	if !exists {
		return nil, fmt.Errorf("user %s not found", req.UserID)
	}

	// Step 2: Get product — in-process call to product.Service
	product, err := s.products.GetProduct(ctx, req.ProductID)
	if err != nil {
		return nil, fmt.Errorf("product lookup: %w", err)
	}

	total := product.Price * float64(req.Quantity)

	// Step 3: Create order — in-process call to order.Repository
	order := &domain.Order{
		ID:        uuid.NewString(),
		UserID:    req.UserID,
		ProductID: req.ProductID,
		Quantity:  req.Quantity,
		Total:     total,
		Status:    "pending",
	}
	if err := s.orders.Create(ctx, order); err != nil {
		return nil, fmt.Errorf("create order: %w", err)
	}

	// Step 4: Process payment — in-process call to payment.Service
	// This step is the experiment hotspot. In microservices this becomes
	// an HTTP/gRPC call — adding serialization + network + retry overhead.
	payment, err := s.payments.ProcessPayment(ctx, order.ID, total)
	if err != nil {
		_ = s.orders.UpdateStatus(ctx, order.ID, "failed")
		return nil, fmt.Errorf("payment: %w", err)
	}

	// Step 5: Mark order paid
	_ = s.orders.UpdateStatus(ctx, order.ID, "paid")

	// Step 6: Publish event — fire-and-forget, never fail the checkout
	_ = s.events.PublishOrderCreated(domain.OrderCreatedEvent{
		OrderID: order.ID,
		UserID:  req.UserID,
		Amount:  total,
	})

	return &Response{
		OrderID:   order.ID,
		PaymentID: payment.ID,
		Total:     total,
		Status:    "paid",
	}, nil
}
