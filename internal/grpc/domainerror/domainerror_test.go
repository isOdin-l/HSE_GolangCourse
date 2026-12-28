package domainerror

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	domain "github.com/isOdin-l/HSE_GolangCourse.git/internal/domain/trip"
)

func TestFrom(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want codes.Code
	}{
		{name: "nil", err: nil, want: codes.OK},
		{name: "validation", err: &domain.ValidationError{Field: "price", Reason: "must not be negative"}, want: codes.InvalidArgument},
		{name: "not found", err: domain.ErrTripNotFound, want: codes.NotFound},
		{name: "completed", err: domain.ErrTripCompleted, want: codes.FailedPrecondition},
		{name: "driver busy", err: domain.ErrDriverBusy, want: codes.AlreadyExists},
		{name: "internal", err: errors.New("db down"), want: codes.Internal},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := From(context.Background(), tt.err)
			if got := status.Code(err); got != tt.want {
				t.Fatalf("code = %s, want %s", got, tt.want)
			}
		})
	}
}
