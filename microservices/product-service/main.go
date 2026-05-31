package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "github.com/lib/pq"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Cache note: mirrors the monolith's in-process product cache (TTL=5s).
// Both sides get the same caching advantage so experiment 2 (CPU hotspot)
// measures isolation cleanly without cache skewing the results.
//
// Note: in a real microservices deployment with multiple replicas, each pod
// would have its own independent cache (no shared memory) — a shared cache
// would require Redis or Memcached. For this single-replica demo, in-process
// is equivalent.

const cacheTTL = 5 * time.Second

type cachedProduct struct {
	p       *Product
	expires time.Time
}

var (
	cacheMu   sync.RWMutex
	cacheByID = make(map[string]cachedProduct)
	listCache struct {
		items   []*Product
		expires time.Time
	}
)

type Product struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	Price float64 `json:"price"`
	Stock int     `json:"stock"`
}

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	db := mustDB()
	defer db.Close()
	registerDBMetrics(db, "product")

	go startGRPCServer(db, ":"+getenv("GRPC_PORT", "9082"))

	mux := http.NewServeMux()

	mux.HandleFunc("/products", func(w http.ResponseWriter, r *http.Request) {
		cacheMu.RLock()
		if listCache.items != nil && time.Now().Before(listCache.expires) {
			products := listCache.items
			cacheMu.RUnlock()
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(products)
			return
		}
		cacheMu.RUnlock()

		rows, err := db.Query(`SELECT id, name, price, stock FROM products ORDER BY name LIMIT 50`)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		defer rows.Close()
		var products []*Product
		for rows.Next() {
			p := &Product{}
			rows.Scan(&p.ID, &p.Name, &p.Price, &p.Stock)
			products = append(products, p)
		}

		cacheMu.Lock()
		listCache.items = products
		listCache.expires = time.Now().Add(cacheTTL)
		cacheMu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(products)
	})

	mux.HandleFunc("/products/", func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/products/")
		if id == "" {
			http.Error(w, "missing product id", http.StatusBadRequest)
			return
		}

		cacheMu.RLock()
		if entry, ok := cacheByID[id]; ok && time.Now().Before(entry.expires) {
			p := entry.p
			cacheMu.RUnlock()
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(p)
			return
		}
		cacheMu.RUnlock()

		p := &Product{}
		err := db.QueryRow(`SELECT id, name, price, stock FROM products WHERE id=$1`, id).
			Scan(&p.ID, &p.Name, &p.Price, &p.Stock)
		if err == sql.ErrNoRows {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		cacheMu.Lock()
		cacheByID[id] = cachedProduct{p: p, expires: time.Now().Add(cacheTTL)}
		cacheMu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(p)
	})

	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"status": "ok", "service": "product-service"})
	})

	mux.Handle("/metrics", promhttp.Handler())

	port := getenv("HTTP_PORT", "8082")
	srv := &http.Server{Addr: ":" + port, Handler: loggingMiddleware(mux),
		ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second}
	slog.Info("product-service starting", "http_port", port, "grpc_port", getenv("GRPC_PORT", "9082"))
	if err := srv.ListenAndServe(); err != nil {
		slog.Error("server error", "error", err)
		os.Exit(1)
	}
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
		Namespace: "product",
		Name:      "http_requests_total",
		Help:      "Total HTTP requests.",
	}, []string{"method", "path", "status"})

	svcHTTPDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: "product",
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
