package notification

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/IBM/sarama"
	"github.com/google/uuid"
)

type Consumer struct {
	db *sql.DB
}

func NewConsumer(db *sql.DB) *Consumer {
	return &Consumer{db: db}
}

func (c *Consumer) Start(ctx context.Context) {
	brokers := strings.Split(os.Getenv("KAFKA_BROKERS"), ",")
	if len(brokers) == 0 || brokers[0] == "" {
		brokers = []string{"localhost:9092"}
	}

	cfg := sarama.NewConfig()
	cfg.Consumer.Return.Errors = true
	cfg.Consumer.Offsets.Initial = sarama.OffsetNewest

	group, err := sarama.NewConsumerGroup(brokers, "notification-consumer", cfg)
	if err != nil {
		slog.Error("failed to create consumer group", "error", err)
		return
	}

	go func() {
		defer group.Close()
		for {
			select {
			case <-ctx.Done():
				return
			default:
				if err := group.Consume(ctx, []string{"order-events"}, c); err != nil {
					slog.Error("consumer error", "error", err)
					time.Sleep(2 * time.Second)
				}
			}
		}
	}()
}

func (c *Consumer) Setup(_ sarama.ConsumerGroupSession) error   { return nil }
func (c *Consumer) Cleanup(_ sarama.ConsumerGroupSession) error { return nil }

func (c *Consumer) ConsumeClaim(session sarama.ConsumerGroupSession, claim sarama.ConsumerGroupClaim) error {
	for msg := range claim.Messages() {
		var evt map[string]interface{}
		if err := json.Unmarshal(msg.Value, &evt); err != nil {
			slog.Error("failed to unmarshal event", "error", err)
			session.MarkMessage(msg, "")
			continue
		}

		orderID, _ := evt["order_id"].(string)
		userID, _ := evt["user_id"].(string)
		eventType, _ := evt["event_type"].(string)

		_, err := c.db.ExecContext(session.Context(),
			`INSERT INTO notifications (id, order_id, user_id, event_type, payload, published)
			 VALUES ($1, $2, $3, $4, $5, TRUE)`,
			uuid.NewString(), orderID, userID, eventType, msg.Value,
		)
		if err != nil {
			slog.Error("failed to store notification", "error", err, "order_id", orderID)
		} else {
			slog.Info("notification stored", "event_type", eventType, "order_id", orderID)
		}

		session.MarkMessage(msg, "")
	}
	return nil
}
