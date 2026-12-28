package broker

import (
	"context"
	"errors"
	"testing"
	"time"
)

// Тестовые топики команд и их DLQ
const (
	testCommandsTopic    = "trip.commands.v1"
	testCommandsDLQTopic = testCommandsTopic + ".dlq"
)

func TestDeadLetterPublisherPublishesOriginalMessage(t *testing.T) {
	publisher := &fakePublisher{}
	dlq := NewDeadLetterPublisher(publisher, testCommandsDLQTopic)

	message := Message{
		Topic:     testCommandsTopic,
		Partition: 3,
		Offset:    77,
		Key:       []byte("driver-1"),
		Value:     []byte(`{"broken":`),
		Headers:   []Header{{Key: "content-type", Value: []byte("application/json")}},
	}
	cause := errors.New("decode failed")

	if err := dlq.Publish(context.Background(), message, "invalid_command", cause); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	if !publisher.called {
		t.Fatal("message was not published")
	}
	if publisher.record.topic != testCommandsDLQTopic {
		t.Errorf("topic = %q, want %s", publisher.record.topic, testCommandsDLQTopic)
	}
	if string(publisher.record.key) != "driver-1" {
		t.Errorf("key = %q, want driver-1", publisher.record.key)
	}
	if string(publisher.record.value) != string(message.Value) {
		t.Errorf("value = %q, want %q", publisher.record.value, message.Value)
	}
	if got := headerValue(t, publisher.record.headers, "content-type"); got != "application/json" {
		t.Errorf("content-type = %q, want application/json", got)
	}
	if got := headerValue(t, publisher.record.headers, headerDLQReason); got != "invalid_command" {
		t.Errorf("dlq.reason = %q, want invalid_command", got)
	}
	if got := headerValue(t, publisher.record.headers, headerDLQError); got != cause.Error() {
		t.Errorf("dlq.error = %q, want %q", got, cause.Error())
	}
	if got := headerValue(t, publisher.record.headers, headerDLQOriginalTopic); got != testCommandsTopic {
		t.Errorf("dlq.original_topic = %q, want %s", got, testCommandsTopic)
	}
	if got := headerValue(t, publisher.record.headers, headerDLQOriginalPartition); got != "3" {
		t.Errorf("dlq.original_partition = %q, want 3", got)
	}
	if got := headerValue(t, publisher.record.headers, headerDLQOriginalOffset); got != "77" {
		t.Errorf("dlq.original_offset = %q, want 77", got)
	}
	if got := headerValue(t, publisher.record.headers, headerDLQOccurredAt); got == "" {
		t.Error("dlq.occurred_at is empty")
	} else if _, err := time.Parse(time.RFC3339, got); err != nil {
		t.Errorf("dlq.occurred_at = %q is not RFC3339: %v", got, err)
	}
}

func TestDeadLetterPublisherPropagatesError(t *testing.T) {
	publishErr := errors.New("broker unavailable")
	dlq := NewDeadLetterPublisher(&fakePublisher{err: publishErr}, testCommandsDLQTopic)

	err := dlq.Publish(context.Background(), Message{}, "invalid_command", errors.New("bad"))
	if !errors.Is(err, publishErr) {
		t.Fatalf("Publish error = %v, want %v", err, publishErr)
	}
}
