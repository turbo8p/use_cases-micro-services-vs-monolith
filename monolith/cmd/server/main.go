package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	_ "net/http/pprof"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/demo/monolith/internal/checkout"
	"github.com/demo/monolith/internal/db"
	"github.com/demo/monolith/internal/domain"
	"github.com/demo/monolith/internal/kafka"
	"github.com/demo/monolith/internal/middleware"
	"github.com/demo/monolith/internal/notification"
	"github.com/demo/monolith/internal/order"
	"github.com/demo/monolith/internal/payment"
	"github.com/demo/monolith/internal/product"
	"github.com/demo/monolith/internal/user"

	"github.com/prometheus/client_golang/prometheus/promhttp"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))

	// ── Single shared database pool ────────────────────────────────────────────
	// All domain services share this pool. This is intentional:
	// experiment 4 demonstrates pool contention when payment holds connections.
	database, err := db.New()
	if err != nil {
		slog.Error("db connect failed", "error", err)
		os.Exit(1)
	}
	defer database.Close()
	db.RegisterDBMetrics(database, "monolith") // exports monolith_db_* gauges

	// ── Kafka (optional — monolith starts even if Kafka is unreachable) ────────
	var producer *kafka.Producer
	if p, err := kafka.NewProducer(); err != nil {
		slog.Warn("kafka unavailable, notifications will be skipped", "error", err)
	} else {
		producer = p
		defer producer.Close()
	}
	eventPub := kafka.NewPublisher(producer)

	// ── Domain service wiring (ALL in-process — zero HTTP between modules) ─────
	//
	//   userSvc, productSvc, paymentSvc, orderRepo
	//       ↓ injected into ↓
	//   checkoutSvc.Checkout()  ← pure function calls, no network
	//
	userSvc    := user.NewService(database)
	productSvc := product.NewService(database)
	paymentSvc := payment.NewService(database)   // reads PAYMENT_MODE / PAYMENT_DELAY_MS / PAYMENT_FAILURE_MODE
	orderRepo  := order.NewRepository(database)

	// TRANSACTION_MODE=sql_tx wraps the three DB writes in a single BEGIN/COMMIT.
	// TRANSACTION_MODE=none (default) runs them as independent statements — data
	// inconsistency is possible and is the "before" state for Experiment 7.
	var transactor domain.Transactor
	if getenv("TRANSACTION_MODE", "none") == "sql_tx" {
		transactor = db.NewTransactor(database)
		slog.Info("transaction mode: sql_tx (atomic checkout)")
	} else {
		slog.Info("transaction mode: none (no atomic checkout)")
	}

	checkoutSvc := checkout.NewService(userSvc, productSvc, paymentSvc, orderRepo, eventPub, transactor)

	// ── HTTP router ────────────────────────────────────────────────────────────
	mux := http.NewServeMux()

	// External-facing endpoints
	user.NewHandler(database).Register(mux)
	product.NewHandler(database).Register(mux)
	checkout.NewHandler(checkoutSvc).Register(mux)

	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"status": "ok", "service": "monolith"})
	})
	mux.Handle("/metrics", promhttp.Handler())

	// ── Notification consumer (goroutine, same process) ────────────────────────
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	notification.NewConsumer(database).Start(ctx)

	// ── pprof — lets you see CPU profiles during experiments ──────────────────
	go func() {
		port := getenv("PPROF_PORT", "6060")
		slog.Info("pprof listening", "addr", ":"+port)
		if err := http.ListenAndServe(":"+port, nil); err != nil {
			slog.Error("pprof error", "error", err)
		}
	}()

	// ── Main HTTP server ───────────────────────────────────────────────────────
	port := getenv("HTTP_PORT", "8080")
	srv := &http.Server{
		Addr:         ":" + port,
		Handler:      middleware.Logging(mux),
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 30 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	slog.Info("monolith started",
		"port", port,
		"db_max_open_conns", database.Stats().MaxOpenConnections,
	)

	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("server error", "error", err)
			os.Exit(1)
		}
	}()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig

	slog.Info("shutting down")
	shutCtx, shutCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutCancel()
	if err := srv.Shutdown(shutCtx); err != nil {
		slog.Error("shutdown error", "error", err)
	}
	fmt.Println("bye")
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
