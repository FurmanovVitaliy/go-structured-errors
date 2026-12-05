package apperror

import (
	"context"
	"errors"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// What the client reads instead of an error it must not see.
const (
	internalMessage = "Internal error"
	canceledMessage = "The request was cancelled"
	deadlineMessage = "The request took too long"
)

// Reporter is told of an error the client does not get as it is: the server's log, with the
// trace_id from ctx, is where it belongs.
type Reporter func(ctx context.Context, err error)

// UnaryServerInterceptor keeps what a handler should not show out of the client's sight. An
// AppError (unwrapped from whatever wraps it), and a status with a code the handler chose, pass. Any other error, and an
// Internal or Unknown status, reach the client as Internal with a generic message, and the
// error itself goes to report. A cancelled call or one past its deadline gets its own code.
func UnaryServerInterceptor(report Reporter) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		resp, err := handler(ctx, req)

		return resp, Sanitize(ctx, err, report)
	}
}

// StreamServerInterceptor is UnaryServerInterceptor for streams: the error a stream ends with.
func StreamServerInterceptor(report Reporter) grpc.StreamServerInterceptor {
	return func(srv any, ss grpc.ServerStream, _ *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		return Sanitize(ss.Context(), handler(srv, ss), report)
	}
}

// Sanitize is the interceptors' rule for one error, for servers that end calls their own way.
func Sanitize(ctx context.Context, err error, report Reporter) error {
	if err == nil {
		return nil
	}

	// The AppError itself, not what wraps it: gRPC takes the status message of a wrapped error
	// from the whole chain's text, "load: [service:code] message".
	var appErr *AppError
	if errors.As(err, &appErr) {
		return appErr
	}

	switch {
	case errors.Is(err, context.Canceled):
		// The client left; nothing on the server went wrong.
		return status.Error(codes.Canceled, canceledMessage)
	case errors.Is(err, context.DeadlineExceeded):
		reportTo(ctx, report, err)

		return status.Error(codes.DeadlineExceeded, deadlineMessage)
	}

	if st, ok := status.FromError(err); ok && st.Code() != codes.Internal && st.Code() != codes.Unknown {
		return err
	}

	reportTo(ctx, report, err)

	return status.Error(codes.Internal, internalMessage)
}

func reportTo(ctx context.Context, report Reporter, err error) {
	if report != nil {
		report(ctx, err)
	}
}
