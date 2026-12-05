package apperror

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	pb "github.com/FurmanovVitaliy/grpc-api/gen/go/errors/errors"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var errTest = New("test-service", "T-001", "Something went wrong").WithGRPCCode(codes.FailedPrecondition)

func detailOf(t *testing.T, err error) *pb.ErrorDetail {
	t.Helper()

	st, ok := status.FromError(err)
	if !ok {
		t.Fatalf("%v is not a gRPC status", err)
	}

	for _, d := range st.Details() {
		if detail, ok := d.(*pb.ErrorDetail); ok {
			return detail
		}
	}

	return nil
}

// Log fields reach the log and never the client: the status carries only the public fields.
func TestLogFieldsStayOutOfTheStatus(t *testing.T) {
	err := errTest.WithField("field", "public").WithLogField("constraint", "users_email_key")

	detail := detailOf(t, err)
	if detail == nil {
		t.Fatal("no ErrorDetail in the status")
	}

	if detail.GetFields()["field"] != "public" {
		t.Errorf("public field lost: %v", detail.GetFields())
	}

	if _, ok := detail.GetFields()["constraint"]; ok {
		t.Errorf("log field reached the client: %v", detail.GetFields())
	}

	if err.LogFields()["constraint"] != "users_email_key" {
		t.Errorf("LogFields() = %v", err.LogFields())
	}

	var logged map[string]any
	if jerr := json.Unmarshal(ToJSON(context.Background(), err), &logged); jerr != nil {
		t.Fatal(jerr)
	}

	if logged["log_fields"].(map[string]any)["constraint"] != "users_email_key" {
		t.Errorf("ToJSON lost the log fields: %v", logged)
	}
}

// Adding log fields does not change the error it was called on, as the other With* methods.
func TestLogFieldsCopy(t *testing.T) {
	base := errTest.WithLogField("a", "1")
	_ = base.AddLogFields(ErrorFields{"b": "2"})

	if _, ok := base.LogFields()["b"]; ok {
		t.Error("AddLogFields changed the error it was called on")
	}

	wrapped := Wrap(errors.New("cause"), base)
	if wrapped.LogFields()["a"] != "1" {
		t.Error("Wrap lost the log fields")
	}

	if !errors.Is(wrapped, errTest) {
		t.Error("log fields changed the error's identity")
	}
}

// ToJSON of any error is valid JSON, whatever its text holds.
func TestToJSON_EscapesAPlainError(t *testing.T) {
	err := errors.New(`a "quoted" \ text` + "\n")

	var logged map[string]string
	if jerr := json.Unmarshal(ToJSON(context.Background(), err), &logged); jerr != nil {
		t.Fatalf("not JSON: %v", jerr)
	}

	if logged["error"] != err.Error() {
		t.Errorf("error = %q", logged["error"])
	}
}

func runUnary(t *testing.T, handlerErr error) ([]error, error) {
	t.Helper()

	var reported []error

	interceptor := UnaryServerInterceptor(func(_ context.Context, err error) { reported = append(reported, err) })

	_, err := interceptor(context.Background(), nil, &grpc.UnaryServerInfo{FullMethod: "/test/Method"},
		func(context.Context, any) (any, error) { return nil, handlerErr })

	return reported, err
}

// What the client sees of an error a handler returns.
func TestUnaryServerInterceptor(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		code     codes.Code
		message  string
		reported bool
	}{
		{"no error", nil, codes.OK, "", false},
		{"an AppError passes as it is", errTest, codes.FailedPrecondition, "Something went wrong", false},
		{"a wrapped AppError too", fmt.Errorf("load: %w", errTest), codes.FailedPrecondition, "Something went wrong", false},
		{"a plain error is hidden", errors.New("dial tcp 10.0.0.5:5432: refused"), codes.Internal, internalMessage, true},
		{"an Internal status is hidden", status.Error(codes.Internal, "pq: relation users"), codes.Internal, internalMessage, true},
		{"an Unknown status is hidden", status.Error(codes.Unknown, "secret detail"), codes.Internal, internalMessage, true},
		{"another status passes", status.Error(codes.NotFound, "game not found"), codes.NotFound, "game not found", false},
		{"a cancelled call", fmt.Errorf("read: %w", context.Canceled), codes.Canceled, canceledMessage, false},
		{"a call past its deadline", context.DeadlineExceeded, codes.DeadlineExceeded, deadlineMessage, true},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			reported, err := runUnary(t, c.err)

			st := status.Convert(err)
			if st.Code() != c.code || st.Message() != c.message {
				t.Errorf("got %v %q, want %v %q", st.Code(), st.Message(), c.code, c.message)
			}

			if (len(reported) > 0) != c.reported {
				t.Errorf("reported %v, want reported: %v", reported, c.reported)
			}

			if c.reported && !errors.Is(reported[0], c.err) {
				t.Errorf("reported %v, not the handler's error", reported[0])
			}
		})
	}
}

func TestStreamServerInterceptor_HidesAPlainError(t *testing.T) {
	var reported []error

	interceptor := StreamServerInterceptor(func(_ context.Context, err error) { reported = append(reported, err) })

	err := interceptor(nil, fakeStream{}, &grpc.StreamServerInfo{FullMethod: "/test/Stream"},
		func(any, grpc.ServerStream) error { return errors.New("redis: connection refused") })

	if st := status.Convert(err); st.Code() != codes.Internal || st.Message() != internalMessage {
		t.Errorf("got %v %q", st.Code(), st.Message())
	}

	if len(reported) != 1 {
		t.Errorf("reported %v", reported)
	}
}

type fakeStream struct{ grpc.ServerStream }

func (fakeStream) Context() context.Context { return context.Background() }
