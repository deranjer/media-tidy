package media

import "context"

// ProgressFunc is told how far a long job has got, in bytes of input read.
type ProgressFunc func(done, total int64)

type progressKey struct{}

// WithProgress returns a context that carries fn to a backend.
func WithProgress(ctx context.Context, fn ProgressFunc) context.Context {
	return context.WithValue(ctx, progressKey{}, fn)
}

// Progress reports progress to the function in ctx, if there is one.
func Progress(ctx context.Context, done, total int64) {
	if fn, ok := ctx.Value(progressKey{}).(ProgressFunc); ok && fn != nil {
		fn(done, total)
	}
}
