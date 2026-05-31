package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/IBM/sarama"
	"github.com/google/uuid"
	_ "github.com/lib/pq"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

var db *sql.DB

var (
	svcHTTPRequests = promauto.NewCounterVec(prometheus.CounterOpts{
		Namespace: "notification",
		Name:      "http_requests_total",
		Help:      "Total HTTP requests handled by notification-service.",
	}, []string{"method", "path", "status"})

	svcHTTPDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: "notification",
		Name:      "http_request_duration_seconds",
		Help:      "HTTP request latency for notification-service.",
		Buckets:   prometheus.DefBuckets,
	}, []string{"method", "path", "status"})

	kafkaEventsProcessed = promauto.NewCounter(prometheus.CounterOpts{
		Namespace: "notification",
		Name:      "kafka_events_processed_total",
		Help:      "Total Kafka order-events consumed and inserted as notifications.",
	})

	kafkaEventsErrors = promauto.NewCounter(prometheus.CounterOpts{
		Namespace: "notification",
		Name:      "kafka_events_errors_total",
		Help:      "Total Kafka events that failed to insert into the notifications table.",
	})
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	db = mustDB()
	defer db.Close()
	registerDBMetrics(db, "notification")

	ctx, cancel := context.WithCancel(context.Background())

	go startConsumer(ctx)

	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"status": "ok", "service": "notification-service"})
	})
	mux.Handle("/metrics", promhttp.Handler())

	port := getenv("HTTP_PORT", "8085")
	srv := &http.Server{Addr: ":" + port, Handler: loggingMiddleware(mux),
		ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second}
	slog.Info("notification-service starting", "port", port)

	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("server error", "error", err)
		}
	}()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	cancel()
	srv.Shutdown(context.Background())
}

type handler struct{}

func (h *handler) Setup(_ sarama.ConsumerGroupSession) error   { return nil }
func (h *handler) Cleanup(_ sarama.ConsumerGroupSession) error { return nil }
func (h *handler) ConsumeClaim(session sarama.ConsumerGroupSession, claim sarama.ConsumerGroupClaim) error {
	for msg := range claim.Messages() {
		var evt map[string]interface{}
		if err := json.Unmarshal(msg.Value, &evt); err != nil {
			slog.Error("unmarshal error", "error", err)
			session.MarkMessage(msg, "")
			continue
		}
		orderID, _ := evt["order_id"].(string)
		userID, _ := evt["user_id"].(string)
		eventType, _ := evt["event_type"].(string)

		_, err := db.ExecContext(session.Context(),
			`INSERT INTO notifications (id, order_id, user_id, event_type, payload, published) VALUES ($1,$2,$3,$4,$5,TRUE)`,
			uuid.NewString(), orderID, userID, eventType, msg.Value,
		)
		if err != nil {
			slog.Error("notification insert failed", "error", err, "order_id", orderID)
			kafkaEventsErrors.Inc()
		} else {
			slog.Info("notification processed", "event_type", eventType, "order_id", orderID)
			kafkaEventsProcessed.Inc()
		}
		session.MarkMessage(msg, "")
	}
	return nil
}

func startConsumer(ctx context.Context) {
	brokers := strings.Split(getenv("KAFKA_BROKERS", "localhost:9092"), ",")
	cfg := sarama.NewConfig()
	cfg.Consumer.Return.Errors = true
	cfg.Consumer.Offsets.Initial = sarama.OffsetNewest

	for {
		group, err := sarama.NewConsumerGroup(brokers, "notification-svc-consumer", cfg)
		if err != nil {
			slog.Error("consumer group error", "error", err)
			time.Sleep(5 * time.Second)
			continue
		}
		for {
			select {
			case <-ctx.Done():
				group.Close()
				return
			default:
				if err := group.Consume(ctx, []string{"order-events"}, &handler{}); err != nil {
					slog.Error("consume error", "error", err)
					time.Sleep(2 * time.Second)
				}
			}
		}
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
	maxOpen, _ := strconv.Atoi(getenv("DB_MAX_OPEN_CONNS", "5"))
	db.SetMaxOpenConns(maxOpen)
	db.SetMaxIdleConns(3)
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

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func loggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		dur := time.Since(start)
		status := strconv.Itoa(rec.status)
		svcHTTPRequests.WithLabelValues(r.Method, r.URL.Path, status).Inc()
		svcHTTPDuration.WithLabelValues(r.Method, r.URL.Path, status).Observe(dur.Seconds())
	})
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
