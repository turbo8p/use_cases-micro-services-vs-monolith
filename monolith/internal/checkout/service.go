// Package checkout orchestrates the checkout flow using in-process function calls.
//
// ALL cross-domain calls here are Go method calls — zero HTTP, zero network.
//
//	CheckoutService.Checkout()
//	  → users.Exists()             ← function call (~nanoseconds)
//	  → products.GetProduct()      ← function call (~nanoseconds)
//	  → [BEGIN tx if TRANSACTION_MODE=sql_tx]
//	  → orders.Create()            ← DB write (joins tx if active)
//	  → payments.ProcessPayment()  ← DB write (joins SAME tx — key insight)
//	  → orders.UpdateStatus()      ← DB write (joins SAME tx)
//	  → [COMMIT or ROLLBACK]
//	  → events.PublishOrderCreated() ← Kafka, after commit
//
// TRANSACTION_MODE=none (default):
//   Three independent ExecContext calls. If payment.ProcessPayment() succeeds
//   but orders.UpdateStatus() fails, the order stays "pending" with a payment
//   record — data inconsistency. This is the BEFORE state for Experiment 7.
//
// TRANSACTION_MODE=sql_tx:
//   All three writes share one BEGIN/COMMIT via domain.Transactor.RunInTx().
//   If any step fails, the entire set is rolled back — zero orphaned rows.
//   This is the AFTER state for Experiment 7.
//
// Microservices comparison:
//   The equivalent guarantee in the microservices architecture requires the
//   Orchestration-based Saga in order-service/orchestrator.go (~150 lines +
//   saga_log table) and still can't provide ACID atomicity.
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
type Service struct {
	users      domain.UserService
	products   domain.ProductService
	payments   domain.PaymentService
	orders     domain.OrderRepository
	events     domain.EventPublisher
	transactor domain.Transactor // nil when TRANSACTION_MODE=none
}

func NewService(
	users domain.UserService,
	products domain.ProductService,
	payments domain.PaymentService,
	orders domain.OrderRepository,
	events domain.EventPublisher,
	transactor domain.Transactor, // pass nil to use TRANSACTION_MODE=none behaviour
) *Service {
	return &Service{
		users:      users,
		products:   products,
		payments:   payments,
		orders:     orders,
		events:     events,
		transactor: transactor,
	}
}

// Checkout is the monolith checkout flow. Every step is an in-process call.
func (s *Service) Checkout(ctx context.Context, req Request) (*Response, error) {
	if req.Quantity <= 0 {
		req.Quantity = 1
	}

	// Steps 1–2: reads — intentionally OUTSIDE the transaction to minimise
	// lock hold time. user.Service and product.Service are read-only here.

	exists, err := s.users.Exists(ctx, req.UserID)
	if err != nil {
		return nil, fmt.Errorf("user lookup: %w", err)
	}
	if !exists {
		return nil, fmt.Errorf("user %s not found", req.UserID)
	}

	product, err := s.products.GetProduct(ctx, req.ProductID)
	if err != nil {
		return nil, fmt.Errorf("product lookup: %w", err)
	}

	total := product.Price * float64(req.Quantity)

	order := &domain.Order{
		ID:        uuid.NewString(),
		UserID:    req.UserID,
		ProductID: req.ProductID,
		Quantity:  req.Quantity,
		Total:     total,
		Status:    "pending",
	}

	// Steps 3–5: DB writes. Behaviour depends on TRANSACTION_MODE.
	var payment *domain.Payment

	doWrites := func(ctx context.Context) error {
		// Step 3: create order — execer() in Repository will join active tx if present
		if err := s.orders.Create(ctx, order); err != nil {
			return fmt.Errorf("create order: %w", err)
		}

		// Step 4: process payment — execer() in Service joins the SAME tx
		// In microservices this becomes an HTTP/gRPC call — no shared tx possible
		var err error
		payment, err = s.payments.ProcessPayment(ctx, order.ID, total)
		if err != nil {
			return fmt.Errorf("payment: %w", err)
		}

		// Step 5: mark order paid — also joins the same tx
		return s.orders.UpdateStatus(ctx, order.ID, "paid")
	}

	if s.transactor != nil {
		// TRANSACTION_MODE=sql_tx: all three writes in one BEGIN/COMMIT.
		// If payment fails → automatic ROLLBACK of the order INSERT.
		// Zero orphaned rows guaranteed by the DB engine.
		err = s.transactor.RunInTx(ctx, doWrites)
	} else {
		// TRANSACTION_MODE=none: three independent statements.
		// If ProcessPayment succeeds but UpdateStatus fails, the order stays
		// "pending" with a payment record — observable inconsistency.
		err = doWrites(ctx)
		if err != nil {
			// Best-effort compensation (not equivalent to a rollback — the
			// order INSERT is already committed and visible to other readers).
			_ = s.orders.UpdateStatus(ctx, order.ID, "failed")
		}
	}
	if err != nil {
		return nil, err
	}

	// Step 6: Publish event AFTER the transaction commits.
	// If the process crashes between commit and publish, the event is lost
	// (at-least-once delivery). Exactly-once would require a transactional
	// outbox pattern — out of scope for this experiment.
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
