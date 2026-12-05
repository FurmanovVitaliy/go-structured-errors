package apperror

import (
	"context"
	"encoding/json"
	"errors"

	"go.opentelemetry.io/otel/trace"
)

// ToJSON marshals an error to a JSON byte slice, suitable for structured logging: an AppError with
// its fields, its log-only fields and the trace_id from the context, any other error as
// {"error": its text}. The error itself is not changed: shared AppError values are safe to log
// from several goroutines.
func ToJSON(ctx context.Context, err error) []byte {
	var appErr *AppError
	if !errors.As(err, &appErr) {
		return plainJSON(err.Error())
	}

	// alias has AppError's fields and none of its methods, so marshaling does not recurse.
	type alias AppError

	var traceID string
	if span := trace.SpanContextFromContext(ctx); span.HasTraceID() {
		traceID = span.TraceID().String()
	}

	b, marshalErr := json.Marshal(&struct {
		*alias

		LogFields ErrorFields `json:"log_fields,omitempty"`
		TraceID   string      `json:"trace_id,omitempty"`
	}{
		alias:     (*alias)(appErr),
		LogFields: appErr.logFields,
		TraceID:   traceID,
	})
	if marshalErr != nil {
		return plainJSON("failed to marshal app error: " + marshalErr.Error())
	}

	return b
}

// plainJSON is {"error": text}, escaped whatever the text holds.
func plainJSON(text string) []byte {
	b, err := json.Marshal(map[string]string{"error": text})
	if err != nil {
		return []byte(`{"error":"unprintable error"}`)
	}

	return b
}
