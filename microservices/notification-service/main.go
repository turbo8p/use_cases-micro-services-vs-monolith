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
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

var db *sql.DB

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	db = mustDB()
	defer db.Close()

	ctx, cancel := context.WithCancel(context.Background())

	go startConsumer(ctx)

	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"status": "ok", "service": "notification-service"})
	})
	mux.Handle("/metrics", promhttp.Handler())

	port := getenv("HTTP_PORT", "8085")
	srv := &http.Server{Addr: ":" + port, Handler: mux,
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
		} else {
			slog.Info("notification processed", "event_type", eventType, "order_id", orderID)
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
