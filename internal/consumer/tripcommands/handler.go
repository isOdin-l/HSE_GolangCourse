package tripcommands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
	"uuid"

	domain "github.com/isOdin-l/HSE_GolangCourse.git/internal/domain/trip"
	"github.com/isOdin-l/HSE_GolangCourse.git/internal/infra/broker"
	"github.com/isOdin-l/HSE_GolangCourse.git/internal/usecase/trip/create"
)

const (
	resultOK        = "ok"
	resultDuplicate = "duplicate"
	resultDLQ       = "dlq"

	reasonInvalidCommand   = "invalid_command"
	reasonProcessingFailed = "processing_failed"
)

type commandCreator interface {
	CreateFromCommand(ctx context.Context, command create.CreateTripCommand) (domain.Trip, bool, error)
}

type deadLetterPublisher interface {
	Publish(ctx context.Context, message broker.Message, reason string, cause error) error
}

type metrics interface {
	CommandConsumed(ctx context.Context, result string)
}

type eventLogger interface {
	Info(ctx context.Context, msg string, args ...any)
	Error(ctx context.Context, msg string, args ...any)
}

type Handler struct {
	creator         commandCreator
	deadLetters     deadLetterPublisher
	metrics         metrics
	log             eventLogger
	databaseTimeout time.Duration
}

func New(
	creator commandCreator,
	deadLetters deadLetterPublisher,
	metrics metrics,
	log eventLogger,
	databaseTimeout time.Duration,
) *Handler {
	return &Handler{
		creator:         creator,
		deadLetters:     deadLetters,
		metrics:         metrics,
		log:             log,
		databaseTimeout: databaseTimeout,
	}
}

func (h *Handler) Handle(ctx context.Context, message broker.Message) error {
	command, err := decodeCommand(message.Value)
	if err != nil {
		return h.moveToDLQ(ctx, message, reasonInvalidCommand, err)
	}

	databaseCtx, cancel := context.WithTimeout(ctx, h.databaseTimeout)
	_, duplicate, err := h.creator.CreateFromCommand(databaseCtx, command)
	cancel()
	if err != nil {
		reason := reasonProcessingFailed
		if errors.Is(err, domain.ErrValidation) {
			reason = reasonInvalidCommand
		}
		return h.moveToDLQ(ctx, message, reason, err)
	}

	if duplicate {
		h.metrics.CommandConsumed(ctx, resultDuplicate)
		h.log.Info(ctx, "trip command already processed",
			"command_id", command.CommandID,
		)

		return nil
	}

	h.metrics.CommandConsumed(ctx, resultOK)
	h.log.Info(ctx, "trip command processed",
		"command_id", command.CommandID,
	)

	return nil
}

func (h *Handler) moveToDLQ(
	ctx context.Context,
	message broker.Message,
	reason string,
	cause error,
) error {
	if err := h.deadLetters.Publish(ctx, message, reason, cause); err != nil {
		h.log.Error(ctx, "publish trip command to dlq",
			"topic", message.Topic,
			"partition", message.Partition,
			"offset", message.Offset,
			"reason", reason,
			"cause", cause,
			"error", err,
		)

		return fmt.Errorf("publish trip command to dlq: %w", err)
	}

	h.metrics.CommandConsumed(ctx, resultDLQ)
	h.log.Error(ctx, "trip command moved to dlq",
		"topic", message.Topic,
		"partition", message.Partition,
		"offset", message.Offset,
		"reason", reason,
		"error", cause,
	)

	return nil
}

type commandPayload struct {
	CommandID  string       `json:"command_id"`
	UserID     string       `json:"user_id"`
	DriverID   string       `json:"driver_id"`
	StartPoint pointPayload `json:"start_point"`
	EndPoint   pointPayload `json:"end_point"`
	Price      *int64       `json:"price"`
	IssuedAt   string       `json:"issued_at"`
}

type pointPayload struct {
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
}

func decodeCommand(value []byte) (create.CreateTripCommand, error) {
	var payload commandPayload
	if err := json.Unmarshal(value, &payload); err != nil {
		return create.CreateTripCommand{}, fmt.Errorf("decode command json: %w", err)
	}

	commandID, err := parseUUID("command_id", payload.CommandID)
	if err != nil {
		return create.CreateTripCommand{}, err
	}

	userID, err := parseUUID("user_id", payload.UserID)
	if err != nil {
		return create.CreateTripCommand{}, err
	}

	driverID, err := parseUUID("driver_id", payload.DriverID)
	if err != nil {
		return create.CreateTripCommand{}, err
	}

	start, err := parsePoint("start_point", payload.StartPoint)
	if err != nil {
		return create.CreateTripCommand{}, err
	}

	end, err := parsePoint("end_point", payload.EndPoint)
	if err != nil {
		return create.CreateTripCommand{}, err
	}

	if payload.Price == nil {
		return create.CreateTripCommand{}, errors.New("price is required")
	}

	issuedAt, err := time.Parse(time.RFC3339, payload.IssuedAt)
	if err != nil {
		return create.CreateTripCommand{}, fmt.Errorf("issued_at: %w", err)
	}

	return create.CreateTripCommand{
		CommandID:        commandID,
		UserID:           userID,
		DriverID:         driverID,
		StartCoordinates: start,
		EndCoordinates:   end,
		Price:            *payload.Price,
		IssuedAt:         issuedAt,
	}, nil
}

func parseUUID(field, value string) (uuid.UUID, error) {
	id, err := uuid.Parse(value)
	if err != nil {
		return uuid.Nil(), fmt.Errorf("%s: invalid uuid: %w", field, err)
	}

	return id, nil
}

func parsePoint(field string, point pointPayload) (domain.Coordinates, error) {
	if point.Latitude == nil {
		return domain.Coordinates{}, fmt.Errorf("%s.latitude is required", field)
	}
	if point.Longitude == nil {
		return domain.Coordinates{}, fmt.Errorf("%s.longitude is required", field)
	}

	return domain.NewCoordinates(*point.Latitude, *point.Longitude), nil
}
