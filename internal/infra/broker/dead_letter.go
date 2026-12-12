package broker

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
)

const (
	headerDLQReason            = "dlq.reason"
	headerDLQError             = "dlq.error"
	headerDLQOriginalTopic     = "dlq.original_topic"
	headerDLQOriginalPartition = "dlq.original_partition"
	headerDLQOriginalOffset    = "dlq.original_offset"
	headerDLQOccurredAt        = "dlq.occurred_at"
)

type DeadLetterPublisher struct {
	publisher Publisher
	topic     string
}

func NewDeadLetterPublisher(publisher Publisher, topic string) *DeadLetterPublisher {
	return &DeadLetterPublisher{publisher: publisher, topic: topic}
}

func (p *DeadLetterPublisher) Publish(
	ctx context.Context,
	message Message,
	reason string,
	cause error,
) error {
	headers := make([]kgo.RecordHeader, 0, len(message.Headers)+6)
	for _, header := range message.Headers {
		headers = append(headers, kgo.RecordHeader{Key: header.Key, Value: header.Value})
	}

	errorText := ""
	if cause != nil {
		errorText = cause.Error()
	}

	headers = append(headers,
		kgo.RecordHeader{Key: headerDLQReason, Value: []byte(reason)},
		kgo.RecordHeader{Key: headerDLQError, Value: []byte(errorText)},
		kgo.RecordHeader{Key: headerDLQOriginalTopic, Value: []byte(message.Topic)},
		kgo.RecordHeader{Key: headerDLQOriginalPartition, Value: []byte(strconv.FormatInt(int64(message.Partition), 10))},
		kgo.RecordHeader{Key: headerDLQOriginalOffset, Value: []byte(strconv.FormatInt(message.Offset, 10))},
		kgo.RecordHeader{Key: headerDLQOccurredAt, Value: []byte(time.Now().UTC().Format(time.RFC3339))},
	)

	if err := p.publisher.Publish(ctx, p.topic, message.Key, message.Value, headers); err != nil {
		return fmt.Errorf("publish dead letter: %w", err)
	}

	return nil
}
