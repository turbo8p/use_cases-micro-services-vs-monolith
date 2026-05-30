package kafka

import (
	"log/slog"

	"github.com/demo/monolith/internal/domain"
	"github.com/google/uuid"
)

// Publisher wraps Producer and implements domain.EventPublisher.
type Publisher struct {
	p *Producer // may be nil if Kafka is unavailable at startup
}

func NewPublisher(p *Producer) *Publisher {
	return &Publisher{p: p}
}

var _ domain.EventPublisher = (*Publisher)(nil)

func (pub *Publisher) PublishOrderCreated(evt domain.OrderCreatedEvent) error {
	if pub.p == nil {
		slog.Warn("kafka unavailable, skipping event publish", "order_id", evt.OrderID)
		return nil
	}
	if evt.EventID == "" {
		evt.EventID = uuid.NewString()
	}
	return pub.p.PublishOrderEvent(OrderEvent{
		EventID:   evt.EventID,
		EventType: "OrderCreated",
		OrderID:   evt.OrderID,
		UserID:    evt.UserID,
		Amount:    evt.Amount,
	})
}
