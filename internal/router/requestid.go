package router

import "context"

// requestIDKey is the context key under which a caller-supplied request id
// rides, so the engine can tag that request's routing record with it and
// the server can later read the decision back paired to the same request
// (LastRoutingFor) instead of trusting the engine-global last record,
// which concurrent requests can overwrite.
type requestIDKey struct{}

// WithRequestID returns a context carrying requestID. The engine tags the
// routing record of each request it serves with the id found on its
// context (recordRouting), so every later reader that presents the same
// id gets exactly that request's decision, never a concurrent one's.
// An empty id is not tagged: callers that do not supply an id keep the
// old engine-global behaviour (LastRouting only).
func WithRequestID(ctx context.Context, requestID string) context.Context {
	if requestID == "" {
		return ctx
	}
	return context.WithValue(ctx, requestIDKey{}, requestID)
}

// RequestIDFromCtx returns the request id carried on ctx, if any.
func RequestIDFromCtx(ctx context.Context) (string, bool) {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id, id != ""
}

// RequestIDString returns the request id carried on ctx, or "" when none.
func RequestIDString(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}
