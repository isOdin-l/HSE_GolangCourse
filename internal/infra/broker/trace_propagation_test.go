package broker

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

func newTestTracer(t *testing.T) (*sdktrace.TracerProvider, *tracetest.SpanRecorder) {
	t.Helper()

	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	t.Cleanup(func() {
		if err := tp.Shutdown(context.Background()); err != nil {
			t.Errorf("shutdown tracer: %v", err)
		}
	})

	return tp, recorder
}

// Продюсер должен инжектить W3C-контекст активного спана в заголовки записи, сохраняя бизнес-заголовки
func TestProducerInjectsTraceContextIntoHeaders(t *testing.T) {
	tp, _ := newTestTracer(t)
	tracer := tp.Tracer("test")

	producer := &Producer{
		tracer:     tracer,
		propagator: propagation.TraceContext{},
	}

	parentCtx, parent := tracer.Start(context.Background(), "handle finish trip")
	_, record, span := producer.prepareRecord(parentCtx, "trip.events.v1",
		[]byte("key"), []byte("value"),
		[]kgo.RecordHeader{{Key: "content-type", Value: []byte("application/json")}},
	)
	span.End()
	parent.End()

	traceparent := headerValue(t, record.Headers, "traceparent")
	wantPrefix := fmt.Sprintf("00-%s-", trace.SpanContextFromContext(parentCtx).TraceID())
	if !strings.HasPrefix(traceparent, wantPrefix) {
		t.Errorf("traceparent = %q, want prefix %q (trace of parent span)", traceparent, wantPrefix)
	}
	if got := headerValue(t, record.Headers, "content-type"); got != "application/json" {
		t.Errorf("content-type = %q, want application/json", got)
	}
}

// Round-trip: заголовок, который пишет продюсер, консюмер извлекает и начинает дочерний спан того же трейса
func TestConsumerSpanContinuesProducerTrace(t *testing.T) {
	tp, recorder := newTestTracer(t)
	tracer := tp.Tracer("test")
	prop := propagation.TraceContext{}

	publishCtx, publishSpan := tracer.Start(context.Background(), "publish", trace.WithSpanKind(trace.SpanKindProducer))
	record := &kgo.Record{Topic: testCommandsTopic}
	prop.Inject(publishCtx, recordCarrier{record: record})
	publishSpan.End()

	consumer := &Consumer{tracer: tracer, propagator: prop}
	processCtx, processSpan := consumer.startRecordSpan(context.Background(), record)
	if !trace.SpanContextFromContext(processCtx).IsValid() {
		t.Fatal("no span in process context")
	}
	processSpan.End()

	process := findSpan(t, recorder, "messaging.process")
	if process.SpanContext().TraceID() != publishSpan.SpanContext().TraceID() {
		t.Errorf("trace id = %s, want producer trace %s", process.SpanContext().TraceID(), publishSpan.SpanContext().TraceID())
	}
	parent := process.Parent()
	if parent.SpanID() != publishSpan.SpanContext().SpanID() {
		t.Errorf("parent span = %s, want producer span %s", parent.SpanID(), publishSpan.SpanContext().SpanID())
	}
	if !parent.IsRemote() {
		t.Error("parent is not marked remote: producer span is from another service")
	}
}

// Без traceparent обработка создаёт новый корневой трейс, а не падает
func TestConsumerSpanStartsNewTraceWithoutHeaders(t *testing.T) {
	tp, recorder := newTestTracer(t)

	consumer := &Consumer{
		tracer:     tp.Tracer("test"),
		propagator: propagation.TraceContext{},
	}

	record := &kgo.Record{Topic: testCommandsTopic}
	processCtx, span := consumer.startRecordSpan(context.Background(), record)
	if !trace.SpanContextFromContext(processCtx).IsValid() {
		t.Fatal("no span in process context")
	}
	span.End()

	if parent := findSpan(t, recorder, "messaging.process").Parent(); parent.IsValid() {
		t.Errorf("span has remote parent %s/%s, want a root span", parent.TraceID(), parent.SpanID())
	}
}

// Порченый traceparent не должен ломать обработку: трейс начнётся заново
func TestConsumerSpanStartsNewTraceWithCorruptHeader(t *testing.T) {
	tp, recorder := newTestTracer(t)

	consumer := &Consumer{
		tracer:     tp.Tracer("test"),
		propagator: propagation.TraceContext{},
	}

	record := &kgo.Record{
		Topic:   testCommandsTopic,
		Headers: []kgo.RecordHeader{{Key: "traceparent", Value: []byte("not-a-traceparent")}},
	}
	processCtx, span := consumer.startRecordSpan(context.Background(), record)
	if !trace.SpanContextFromContext(processCtx).IsValid() {
		t.Fatal("no span in process context")
	}
	span.End()

	if parent := findSpan(t, recorder, "messaging.process").Parent(); parent.IsValid() {
		t.Errorf("span has remote parent %s/%s, want a root span", parent.TraceID(), parent.SpanID())
	}
}

func findSpan(t *testing.T, recorder *tracetest.SpanRecorder, name string) sdktrace.ReadOnlySpan {
	t.Helper()

	for _, span := range recorder.Ended() {
		if span.Name() == name {
			return span
		}
	}
	t.Fatalf("span %q was not recorded", name)

	return nil
}
