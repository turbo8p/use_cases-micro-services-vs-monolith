// Package payment implements domain.PaymentService.
// Controlled by env vars so experiments can inject CPU load, delays, and failures
// without changing code — just restart with different environment.
package payment

import (
	"context"
	"crypto/md5"
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"runtime"
	"strconv"
	"time"

	"github.com/demo/monolith/internal/domain"
	"github.com/google/uuid"
)

type Service struct {
	db          *sql.DB
	mode        string // normal | cpu_heavy
	delayMS     int
	failureMode string // none | error | panic | timeout
}

func NewService(db *sql.DB) *Service {
	delayMS, _ := strconv.Atoi(getenv("PAYMENT_DELAY_MS", "0"))
	return &Service{
		db:          db,
		mode:        getenv("PAYMENT_MODE", "normal"),
		delayMS:     delayMS,
		failureMode: getenv("PAYMENT_FAILURE_MODE", "none"),
	}
}

// Verify interface compliance at compile time.
var _ domain.PaymentService = (*Service)(nil)

func (s *Service) ProcessPayment(ctx context.Context, orderID string, amount float64) (*domain.Payment, error) {
	// ── Injected failure modes (for experiments 2, 3, 5) ──────────────────
	switch s.failureMode {
	case "panic":
		// Kills the monolith process — demonstrates blast radius vs microservices.
		panic("payment module panicked (PAYMENT_FAILURE_MODE=panic)")
	case "error":
		return nil, fmt.Errorf("payment failed (injected error)")
	case "timeout":
		// Hold goroutine + DB connection slot — demonstrates goroutine/pool exhaustion.
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(60 * time.Second):
		}
	}

	// Artificial latency — demonstrates slow-dependency propagation (experiment 3).
	if s.delayMS > 0 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Duration(s.delayMS) * time.Millisecond):
		}
	}

	// CPU burn — demonstrates CPU contention across modules (experiment 2).
	// In the monolith this steals goroutine scheduler time from ALL handlers.
	if s.mode == "cpu_heavy" {
		cpuBurn(50 * time.Millisecond)
	}

	pay := &domain.Payment{
		ID:      uuid.NewString(),
		OrderID: orderID,
		Amount:  amount,
		Status:  "success",
	}

	// Use execer so the payment INSERT joins the active transaction when
	// TRANSACTION_MODE=sql_tx. This is the key insight: because payment.Service
	// and order.Repository share the same *sql.DB, the *sql.Tx from context
	// spans both — one BEGIN covers the order INSERT, payment INSERT, and
	// order status UPDATE. If any step fails, all three are rolled back.
	_, err := s.execer(ctx).ExecContext(ctx,
		`INSERT INTO payments (id, order_id, amount, status) VALUES ($1, $2, $3, $4)`,
		pay.ID, pay.OrderID, pay.Amount, pay.Status,
	)
	if err != nil {
		slog.Error("payment insert failed", "error", err)
		return nil, err
	}
	return pay, nil
}

// execer returns the active *sql.Tx from ctx if one was injected by RunInTx,
// otherwise falls back to the shared DB pool.
func (s *Service) execer(ctx context.Context) interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
} {
	if tx := domain.TxFromContext(ctx); tx != nil {
		return tx
	}
	return s.db
}

// cpuBurn spins the CPU for duration d.
// In the monolith: competes with product/user handlers for GOMAXPROCS goroutine slots.
// In the payment microservice: isolated to its own container — other services unaffected.
func cpuBurn(d time.Duration) {
	deadline := time.Now().Add(d)
	var sink [16]byte
	for time.Now().Before(deadline) {
		sink = md5.Sum([]byte(fmt.Sprintf("%d", runtime.NumGoroutine())))
	}
	_ = sink
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
