// Order-service: checkout orchestrator.
//
// COMM_MODE=http  (default)  — calls user/product/payment via HTTP/1.1
// COMM_MODE=grpc             — calls user/product/payment via gRPC (HTTP/2 + JSON)
//
// This single env var switch makes Experiment 0 (Invocation Cost) easy to run:
// bring up one stack, run the test twice with different COMM_MODE values.
package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/IBM/sarama"
	"github.com/google/uuid"
	_ "github.com/lib/pq"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type CheckoutRequest struct {
	UserID    string `json:"user_id"`
	ProductID string `json:"product_id"`
	Quantity  int    `json:"quantity"`
}

type CheckoutResponse struct {
	OrderID   string  `json:"order_id"`
	PaymentID string  `json:"payment_id"`
	Total     float64 `json:"total"`
	Status    string  `json:"status"`
	CommMode  string  `json:"comm_mode"` // "http" or "grpc" — visible in response for debugging
}

type OrderEvent struct {
	EventID   string    `json:"event_id"`
	EventType string    `json:"event_type"`
	OrderID   string    `json:"order_id"`
	UserID    string    `json:"user_id"`
	Amount    float64   `json:"amount"`
	CreatedAt time.Time `json:"created_at"`
}

var (
	db                *sql.DB
	kafkaProducer     sarama.SyncProducer
	commMode          string // "http" or "grpc"
	userServiceURL    string
	productServiceURL string
	paymentServiceURL string

	// gRPC clients — populated when commMode == "grpc"
	grpcUser    *grpcUserClient
	grpcProduct *grpcProductClient
	grpcPayment *grpcPaymentClient

	// orchestrator drives the checkout saga (Experiment 7)
	orch *CheckoutOrchestrator
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))

	db = mustDB()
	defer db.Close()
	registerDBMetrics(db, "order")

	commMode = getenv("COMM_MODE", "http")

	userServiceURL    = getenv("USER_SERVICE_URL",    "http://user-service:8081")
	productServiceURL = getenv("PRODUCT_SERVICE_URL", "http://product-service:8082")
	paymentServiceURL = getenv("PAYMENT_SERVICE_URL", "http://payment-service:8084")

	if commMode == "grpc" {
		userGRPCAddr    := getenv("USER_GRPC_ADDR",    "user-service:9081")
		productGRPCAddr := getenv("PRODUCT_GRPC_ADDR", "product-service:9082")
		paymentGRPCAddr := getenv("PAYMENT_GRPC_ADDR", "payment-service:9084")

		var err error
		grpcUser, grpcProduct, grpcPayment, err = newGRPCClients(userGRPCAddr, productGRPCAddr, paymentGRPCAddr)
		if err != nil {
			slog.Error("failed to connect gRPC clients, falling back to http", "error", err)
			commMode = "http"
		}
	}

	kafkaProducer = mustKafka()
	if kafkaProducer != nil {
		defer kafkaProducer.Close()
	}

	// Build the checkout orchestrator with a transport-agnostic payFn closure
	// so it works with both COMM_MODE=http and COMM_MODE=grpc.
	if commMode == "grpc" {
		orch = NewCheckoutOrchestrator(db, func(ctx context.Context, orderID string, amount float64) (string, error) {
			res, err := grpcPayment.ProcessPayment(ctx, orderID, amount)
			if err != nil {
				return "", err
			}
			return res.PaymentID, nil
		})
	} else {
		orch = NewCheckoutOrchestrator(db, func(ctx context.Context, orderID string, amount float64) (string, error) {
			payReqBody, _ := json.Marshal(map[string]interface{}{"order_id": orderID, "amount": amount})
			payResp, err := http.Post(paymentServiceURL+"/payments/process", "application/json", bytes.NewReader(payReqBody))
			if err != nil {
				return "", fmt.Errorf("payment service unreachable: %w", err)
			}
			defer payResp.Body.Close()
			if payResp.StatusCode >= 400 {
				return "", fmt.Errorf("payment service returned %d", payResp.StatusCode)
			}
			var payResult struct {
				PaymentID string `json:"payment_id"`
			}
			bodyBytes, _ := io.ReadAll(payResp.Body)
			json.Unmarshal(bodyBytes, &payResult)
			return payResult.PaymentID, nil
		})
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/checkout", handleCheckout)
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{
			"status": "ok", "service": "order-service", "comm_mode": commMode,
		})
	})
	mux.Handle("/metrics", promhttp.Handler())

	port := getenv("HTTP_PORT", "8083")
	srv := &http.Server{Addr: ":" + port, Handler: loggingMiddleware(mux),
		ReadTimeout: 60 * time.Second, WriteTimeout: 60 * time.Second}
	slog.Info("order-service starting", "port", port, "comm_mode", commMode)
	if err := srv.ListenAndServe(); err != nil {
		slog.Error("server error", "error", err)
		os.Exit(1)
	}
}

func handleCheckout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req CheckoutRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if req.Quantity <= 0 {
		req.Quantity = 1
	}

	ctx := r.Context()

	if commMode == "grpc" {
		handleCheckoutGRPC(w, r, req)
		return
	}

	// ── HTTP mode: each step is an HTTP call to another service ──────────────
	// This adds: TCP overhead, HTTP framing, JSON serialization per hop,
	// connection pool management, HTTP client timeout logic.

	// Step 1: validate user (HTTP GET + JSON decode)
	resp, err := http.Get(userServiceURL + "/users/exists/" + req.UserID)
	if err != nil || resp.StatusCode != http.StatusOK {
		http.Error(w, "user validation failed", http.StatusBadRequest)
		return
	}
	var existsBody map[string]bool
	json.NewDecoder(resp.Body).Decode(&existsBody)
	resp.Body.Close()
	if !existsBody["exists"] {
		http.Error(w, "user not found", http.StatusBadRequest)
		return
	}

	// Step 2: get product (HTTP GET + JSON decode)
	pResp, err := http.Get(productServiceURL + "/products/" + req.ProductID)
	if err != nil || pResp.StatusCode != http.StatusOK {
		http.Error(w, "product not found", http.StatusBadRequest)
		return
	}
	var product struct {
		ID    string  `json:"id"`
		Price float64 `json:"price"`
	}
	json.NewDecoder(pResp.Body).Decode(&product)
	pResp.Body.Close()

	total := product.Price * float64(req.Quantity)

	// Steps 3–5: orchestration-based saga (create order → payment → mark paid).
	// The orchestrator persists saga state to saga_log and runs compensations on failure.
	result, err := orch.RunCheckout(ctx, OrchestratorRequest{
		UserID: req.UserID, ProductID: req.ProductID, Quantity: req.Quantity, Total: total,
	})
	if err != nil {
		http.Error(w, "checkout saga failed: "+err.Error(), http.StatusPaymentRequired)
		return
	}

	publishEvent(result.OrderID, req.UserID, total)

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(CheckoutResponse{
		OrderID: result.OrderID, PaymentID: result.PaymentID,
		Total: total, Status: "paid", CommMode: "http",
	})
}

func handleCheckoutGRPC(w http.ResponseWriter, r *http.Request, req CheckoutRequest) {
	ctx := r.Context()

	// Step 1: validate user (gRPC call — HTTP/2 + JSON, persistent connection)
	exists, err := grpcUser.Exists(ctx, req.UserID)
	if err != nil || !exists {
		http.Error(w, "user not found", http.StatusBadRequest)
		return
	}

	// Step 2: get product (gRPC call)
	product, err := grpcProduct.GetProduct(ctx, req.ProductID)
	if err != nil {
		http.Error(w, "product not found: "+err.Error(), http.StatusBadRequest)
		return
	}

	total := product.Price * float64(req.Quantity)

	// Steps 3–5: orchestration-based saga (create order → payment → mark paid).
	result, err := orch.RunCheckout(ctx, OrchestratorRequest{
		UserID: req.UserID, ProductID: req.ProductID, Quantity: req.Quantity, Total: total,
	})
	if err != nil {
		http.Error(w, "checkout saga failed: "+err.Error(), http.StatusPaymentRequired)
		return
	}

	publishEvent(result.OrderID, req.UserID, total)

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(CheckoutResponse{
		OrderID: result.OrderID, PaymentID: result.PaymentID,
		Total: total, Status: "paid", CommMode: "grpc",
	})
}

func publishEvent(orderID, userID string, amount float64) {
	if kafkaProducer == nil {
		return
	}
	evt := OrderEvent{
		EventID: uuid.NewString(), EventType: "OrderCreated",
		OrderID: orderID, UserID: userID, Amount: amount, CreatedAt: time.Now(),
	}
	payload, _ := json.Marshal(evt)
	msg := &sarama.ProducerMessage{
		Topic: "order-events",
		Key:   sarama.StringEncoder(orderID),
		Value: sarama.ByteEncoder(payload),
	}
	if _, _, err := kafkaProducer.SendMessage(msg); err != nil {
		slog.Warn("kafka publish failed", "error", err)
	}
}

func mustKafka() sarama.SyncProducer {
	brokers := strings.Split(getenv("KAFKA_BROKERS", "localhost:9092"), ",")
	cfg := sarama.NewConfig()
	cfg.Producer.RequiredAcks = sarama.WaitForLocal
	cfg.Producer.Retry.Max = 3
	cfg.Producer.Return.Successes = true
	cfg.Net.DialTimeout = 10 * time.Second
	p, err := sarama.NewSyncProducer(brokers, cfg)
	if err != nil {
		slog.Warn("kafka unavailable", "error", err)
		return nil
	}
	return p
}

func mustDB() *sql.DB {
	dsn := fmt.Sprintf("host=%s port=%s user=%s password=%s dbname=%s sslmode=disable",
		getenv("DB_HOST", "localhost"), getenv("DB_PORT", "5432"),
		getenv("DB_USER", "demo"), getenv("DB_PASSWORD", "demo"),
		getenv("DB_NAME", "commerce"))
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		slog.Error("db open", "error", err)
		os.Exit(1)
	}
	maxOpen, _ := strconv.Atoi(getenv("DB_MAX_OPEN_CONNS", "10"))
	db.SetMaxOpenConns(maxOpen)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(5 * time.Minute)
	for i := 0; i < 30; i++ {
		if err := db.Ping(); err == nil {
			return db
		}
		time.Sleep(2 * time.Second)
	}
	slog.Error("db never ready")
	os.Exit(1)
	return nil
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}


var (
	svcHTTPRequests = promauto.NewCounterVec(prometheus.CounterOpts{
		Namespace: "order",
		Name:      "http_requests_total",
		Help:      "Total HTTP requests.",
	}, []string{"method", "path", "status"})

	svcHTTPDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: "order",
		Name:      "http_request_duration_seconds",
		Help:      "HTTP request latency.",
		Buckets:   []float64{.001, .005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5},
	}, []string{"method", "path", "status"})
)

func loggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rw := &statusWriter{ResponseWriter: w, status: 200}
		next.ServeHTTP(rw, r)
		dur := time.Since(start)
		status := strconv.Itoa(rw.status)
		slog.Info("request", "method", r.Method, "path", r.URL.Path, "status", rw.status, "latency_ms", dur.Milliseconds())
		svcHTTPRequests.WithLabelValues(r.Method, r.URL.Path, status).Inc()
		svcHTTPDuration.WithLabelValues(r.Method, r.URL.Path, status).Observe(dur.Seconds())
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (sw *statusWriter) WriteHeader(code int) {
	sw.status = code
	sw.ResponseWriter.WriteHeader(code)
}

// registerDBMetrics starts a background goroutine that samples sql.DBStats
// every 5 seconds and exports them as Prometheus gauges.
func registerDBMetrics(database *sql.DB, namespace string) {
	openConns := promauto.NewGauge(prometheus.GaugeOpts{
		Namespace: namespace, Name: "db_open_connections",
		Help: "Current open DB connections (in-use + idle).",
	})
	inUse := promauto.NewGauge(prometheus.GaugeOpts{
		Namespace: namespace, Name: "db_in_use_connections",
		Help: "DB connections currently executing queries.",
	})
	idle := promauto.NewGauge(prometheus.GaugeOpts{
		Namespace: namespace, Name: "db_idle_connections",
		Help: "Idle DB connections in the pool.",
	})
	waitCount := promauto.NewGauge(prometheus.GaugeOpts{
		Namespace: namespace, Name: "db_wait_count_total",
		Help: "Cumulative goroutine waits for a DB connection.",
	})
	waitDuration := promauto.NewGauge(prometheus.GaugeOpts{
		Namespace: namespace, Name: "db_wait_duration_seconds_total",
		Help: "Cumulative time spent waiting for a DB connection.",
	})
	maxOpen := promauto.NewGauge(prometheus.GaugeOpts{
		Namespace: namespace, Name: "db_max_open_connections",
		Help: "Configured DB_MAX_OPEN_CONNS limit.",
	})
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		for range ticker.C {
			s := database.Stats()
			openConns.Set(float64(s.OpenConnections))
			inUse.Set(float64(s.InUse))
			idle.Set(float64(s.Idle))
			waitCount.Set(float64(s.WaitCount))
			waitDuration.Set(s.WaitDuration.Seconds())
			maxOpen.Set(float64(s.MaxOpenConnections))
		}
	}()
}
