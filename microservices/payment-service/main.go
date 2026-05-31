package main

import (
	"crypto/md5"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"time"

	"github.com/google/uuid"
	_ "github.com/lib/pq"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type ProcessRequest struct {
	OrderID string  `json:"order_id"`
	Amount  float64 `json:"amount"`
}

type ProcessResponse struct {
	PaymentID string  `json:"payment_id"`
	OrderID   string  `json:"order_id"`
	Amount    float64 `json:"amount"`
	Status    string  `json:"status"`
}

var (
	gMode        string
	gDelayMS     int
	gFailureMode string
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	db := mustDB()
	defer db.Close()
	registerDBMetrics(db, "payment")

	gMode = getenv("PAYMENT_MODE", "normal")
	gDelayMS, _ = strconv.Atoi(getenv("PAYMENT_DELAY_MS", "0"))
	gFailureMode = getenv("PAYMENT_FAILURE_MODE", "none")

	grpcPort := getenv("GRPC_PORT", "9084")
	go startGRPCServer(db, ":"+grpcPort, gMode, gDelayMS, gFailureMode)

	mux := http.NewServeMux()

	mux.HandleFunc("/payments/process", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		var req ProcessRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}

		ctx := r.Context()

		switch gFailureMode {
		case "panic":
			panic("payment-service HTTP panic (injected)")
		case "error":
			http.Error(w, "payment failed (injected error)", http.StatusUnprocessableEntity)
			return
		case "timeout":
			select {
			case <-ctx.Done():
				http.Error(w, "request cancelled", http.StatusServiceUnavailable)
				return
			case <-time.After(60 * time.Second):
			}
		}

		if gDelayMS > 0 {
			select {
			case <-ctx.Done():
				http.Error(w, "request cancelled", http.StatusServiceUnavailable)
				return
			case <-time.After(time.Duration(gDelayMS) * time.Millisecond):
			}
		}

		if gMode == "cpu_heavy" {
			cpuBurn(50 * time.Millisecond)
		}

		paymentID := uuid.NewString()
		_, err := db.ExecContext(ctx,
			`INSERT INTO payments (id, order_id, amount, status) VALUES ($1,$2,$3,'success')`,
			paymentID, req.OrderID, req.Amount,
		)
		if err != nil {
			http.Error(w, "db error: "+err.Error(), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(ProcessResponse{
			PaymentID: paymentID,
			OrderID:   req.OrderID,
			Amount:    req.Amount,
			Status:    "success",
		})
	})

	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"status": "ok", "service": "payment-service"})
	})

	mux.Handle("/metrics", promhttp.Handler())

	port := getenv("HTTP_PORT", "8084")
	srv := &http.Server{Addr: ":" + port, Handler: loggingMiddleware(mux),
		ReadTimeout: 60 * time.Second, WriteTimeout: 60 * time.Second}
	slog.Info("payment-service starting", "http_port", port, "grpc_port", grpcPort,
		"mode", gMode, "delay_ms", gDelayMS, "failure_mode", gFailureMode)
	if err := srv.ListenAndServe(); err != nil {
		slog.Error("server error", "error", err)
		os.Exit(1)
	}
}

func cpuBurn(d time.Duration) {
	deadline := time.Now().Add(d)
	var sink [16]byte
	for time.Now().Before(deadline) {
		sink = md5.Sum([]byte(fmt.Sprintf("%d", runtime.NumGoroutine())))
	}
	_ = sink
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
		Namespace: "payment",
		Name:      "http_requests_total",
		Help:      "Total HTTP requests.",
	}, []string{"method", "path", "status"})

	svcHTTPDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: "payment",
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
