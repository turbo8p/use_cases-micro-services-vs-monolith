package main

// CheckoutOrchestrator implements the Orchestration-based Saga pattern for checkout.
//
// Unlike a database transaction (single BEGIN/COMMIT), the orchestrator must:
//   1. Persist its state to saga_log so it survives crashes
//   2. Explicitly design and implement each compensating action
//   3. Accept that it cannot atomically undo a payment already committed by
//      payment-service (the ACID gap: ghost payments are possible)
//   4. Run compensations as new forward writes, not invisible rollbacks
//
// State machine:
//
//	started → order_created → payment_done → completed
//	              ↓                ↓
//	        compensating ←── compensating
//	              ↓
//	         compensated | failed
//
// Complexity vs monolith:
//
//	Monolith:     db.RunInTx(ctx, fn)     — 1 call, ~15 lines
//	Orchestrator: ~150 lines + saga_log table + explicit compensation logic

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
)

// SagaStatus represents the state of a checkout saga.
type SagaStatus string

const (
	SagaStarted      SagaStatus = "started"
	SagaOrderCreated SagaStatus = "order_created"
	SagaPaymentDone  SagaStatus = "payment_done"
	SagaCompleted    SagaStatus = "completed"
	SagaCompensating SagaStatus = "compensating"
	SagaCompensated  SagaStatus = "compensated"
	SagaFailed       SagaStatus = "failed"
)

// PayFn sends a payment command to payment-service and returns the payment ID.
// The closure is injected at construction time, keeping the orchestrator
// transport-agnostic (HTTP or gRPC, controlled by COMM_MODE).
type PayFn func(ctx context.Context, orderID string, amount float64) (paymentID string, err error)

// CheckoutOrchestrator drives the checkout saga.
type CheckoutOrchestrator struct {
	db    *sql.DB
	payFn PayFn
}

func NewCheckoutOrchestrator(database *sql.DB, pay PayFn) *CheckoutOrchestrator {
	return &CheckoutOrchestrator{db: database, payFn: pay}
}

// OrchestratorRequest carries the inputs for a checkout saga run.
type OrchestratorRequest struct {
	UserID    string
	ProductID string
	Quantity  int
	Total     float64
}

// OrchestratorResult carries the outputs of a successful checkout saga.
type OrchestratorResult struct {
	OrderID   string
	PaymentID string
	Total     float64
	SagaID    string
}

// RunCheckout executes the checkout saga. Every state transition is persisted
// to saga_log before taking the next action, so a crashed process can be
// inspected and replayed. Compensations run in-line on failure.
func (o *CheckoutOrchestrator) RunCheckout(ctx context.Context, req OrchestratorRequest) (*OrchestratorResult, error) {
	sagaID := uuid.NewString()
	orderID := uuid.NewString()

	// Persist initial state — crash here leaves a "started" row, which is
	// detectable as a stuck saga that never advanced.
	o.updateSaga(sagaID, SagaStarted, orderID, req.UserID, req.Total, "", "")

	// ── Step 1: Create order (local DB) ─────────────────────────────────────
	if err := o.createOrder(ctx, orderID, req); err != nil {
		o.updateSaga(sagaID, SagaFailed, orderID, req.UserID, req.Total, "", err.Error())
		return nil, fmt.Errorf("saga %s: create order: %w", sagaID, err)
	}
	o.updateSaga(sagaID, SagaOrderCreated, orderID, req.UserID, req.Total, "", "")

	// ── Step 2: Process payment (network command to payment-service) ─────────
	paymentID, err := o.payFn(ctx, orderID, req.Total)
	if err != nil {
		// Payment-service returned an error — we may or may not have a ghost
		// payment (depends on whether the error was before or after its INSERT).
		o.updateSaga(sagaID, SagaCompensating, orderID, req.UserID, req.Total, "", err.Error())
		o.compensateOrder(sagaID, orderID)
		return nil, fmt.Errorf("saga %s: payment failed (compensation ran): %w", sagaID, err)
	}
	o.updateSaga(sagaID, SagaPaymentDone, orderID, req.UserID, req.Total, paymentID, "")

	// ── Step 3: Mark order paid (local DB) ──────────────────────────────────
	if err := o.markOrderPaid(ctx, orderID); err != nil {
		// Payment succeeded but we failed to record it locally.
		// Ghost payment: payment-service has a committed payment row we cannot
		// undo because we have no rollback mechanism across service boundaries.
		o.updateSaga(sagaID, SagaCompensating, orderID, req.UserID, req.Total, paymentID, err.Error())
		slog.Error("saga: ghost payment — payment committed but order not marked paid",
			"saga_id", sagaID, "payment_id", paymentID, "order_id", orderID)
		o.compensateOrder(sagaID, orderID)
		return nil, fmt.Errorf("saga %s: mark paid failed (ghost payment possible, saga_id=%s): %w", sagaID, sagaID, err)
	}
	o.updateSaga(sagaID, SagaCompleted, orderID, req.UserID, req.Total, paymentID, "")

	return &OrchestratorResult{
		OrderID:   orderID,
		PaymentID: paymentID,
		Total:     req.Total,
		SagaID:    sagaID,
	}, nil
}

// createOrder inserts an order row with status 'pending'.
func (o *CheckoutOrchestrator) createOrder(ctx context.Context, orderID string, req OrchestratorRequest) error {
	_, err := o.db.ExecContext(ctx,
		`INSERT INTO orders (id, user_id, product_id, quantity, total, status) VALUES ($1,$2,$3,$4,$5,'pending')`,
		orderID, req.UserID, req.ProductID, req.Quantity, req.Total,
	)
	return err
}

// markOrderPaid updates the order status to 'paid'.
func (o *CheckoutOrchestrator) markOrderPaid(ctx context.Context, orderID string) error {
	_, err := o.db.ExecContext(ctx, `UPDATE orders SET status='paid' WHERE id=$1`, orderID)
	return err
}

// compensateOrder marks the order 'cancelled' as the compensation for a failed saga.
// This is a forward write, not a rollback — the 'pending' row is already visible
// to other readers and must be explicitly overwritten.
func (o *CheckoutOrchestrator) compensateOrder(sagaID, orderID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := o.db.ExecContext(ctx, `UPDATE orders SET status='cancelled' WHERE id=$1`, orderID); err != nil {
		// Log but do not panic — compensation failure is handled via saga_log inspection.
		slog.Error("saga: compensateOrder failed", "saga_id", sagaID, "order_id", orderID, "error", err)
		o.updateSaga(sagaID, SagaFailed, orderID, "", 0, "", "compensation failed: "+err.Error())
		return
	}
	o.updateSaga(sagaID, SagaCompensated, orderID, "", 0, "", "")
}

// updateSaga upserts the saga state into saga_log.
// Never panics — if the log write fails we log and continue so that
// compensation always runs even when the DB is degraded.
func (o *CheckoutOrchestrator) updateSaga(
	sagaID string, status SagaStatus,
	orderID, userID string, amount float64,
	paymentID, errMsg string,
) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	_, err := o.db.ExecContext(ctx, `
		INSERT INTO saga_log (saga_id, status, order_id, user_id, amount, payment_id, error_msg, updated_at)
		VALUES ($1, $2, $3, $4, $5, NULLIF($6,''), NULLIF($7,''), NOW())
		ON CONFLICT (saga_id) DO UPDATE SET
			status     = EXCLUDED.status,
			order_id   = COALESCE(EXCLUDED.order_id,   saga_log.order_id),
			user_id    = COALESCE(EXCLUDED.user_id,    saga_log.user_id),
			amount     = COALESCE(EXCLUDED.amount,     saga_log.amount),
			payment_id = COALESCE(EXCLUDED.payment_id, saga_log.payment_id),
			error_msg  = EXCLUDED.error_msg,
			updated_at = NOW()`,
		sagaID, string(status), orderID, userID, amount, paymentID, errMsg,
	)
	if err != nil {
		slog.Error("saga_log update failed", "saga_id", sagaID, "status", status, "error", err)
	}
}
