package events

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/segmentio/kafka-go"
)

type Event struct {
	ID          string
	Type        string
	AggregateID string
	Payload     json.RawMessage
	OccurredAt  time.Time
}

type Envelope struct {
	SchemaVersion string          `json:"schemaVersion"`
	ID            string          `json:"id"`
	Type          string          `json:"type"`
	AggregateID   string          `json:"aggregateId"`
	OccurredAt    string          `json:"occurredAt"`
	Payload       json.RawMessage `json:"payload"`
}

type Publisher interface {
	Publish(context.Context, Event) error
}

type LogPublisher struct{}

func (LogPublisher) Publish(_ context.Context, event Event) error {
	encoded, _ := json.Marshal(envelope(event))
	log.Printf("domain_event %s", encoded)
	return nil
}

type KafkaPublisher struct {
	writer *kafka.Writer
	prefix string
}

func NewKafkaPublisher(brokers []string, prefix string) *KafkaPublisher {
	return &KafkaPublisher{prefix: prefix, writer: &kafka.Writer{
		Addr: kafka.TCP(brokers...), Balancer: &kafka.Hash{}, RequiredAcks: kafka.RequireAll,
		AllowAutoTopicCreation: true, MaxAttempts: 5, WriteTimeout: 10 * time.Second,
	}}
}

func (p *KafkaPublisher) Publish(ctx context.Context, event Event) error {
	encoded, err := json.Marshal(envelope(event))
	if err != nil {
		return err
	}
	return p.writer.WriteMessages(ctx, kafka.Message{
		Topic: p.prefix + "." + event.Type,
		Key:   []byte(event.AggregateID), Value: encoded,
		Headers: []kafka.Header{{Key: "content-type", Value: []byte("application/json")}, {Key: "schema-version", Value: []byte("1")}},
		Time:    time.Now().UTC(),
	})
}

func (p *KafkaPublisher) Close() error { return p.writer.Close() }

type DaprPublisher struct {
	Endpoint string
	PubSub   string
	Prefix   string
	Client   *http.Client
}

func (p DaprPublisher) Publish(ctx context.Context, event Event) error {
	encoded, err := json.Marshal(envelope(event))
	if err != nil {
		return err
	}
	topic := p.Prefix + "." + event.Type
	url := strings.TrimRight(p.Endpoint, "/") + "/v1.0/publish/" + p.PubSub + "/" + topic
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(encoded))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	client := p.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("Dapr publish returned %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

func envelope(event Event) Envelope {
	occurred := event.OccurredAt
	if occurred.IsZero() {
		occurred = time.Now().UTC()
	}
	return Envelope{SchemaVersion: "1", ID: event.ID, Type: event.Type,
		AggregateID: event.AggregateID, OccurredAt: occurred.UTC().Format(time.RFC3339Nano), Payload: event.Payload}
}
