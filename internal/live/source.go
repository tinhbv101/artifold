package live

import "context"

// SourceAutomation marks writes made by an automation rule, so the events they cause never trigger automations again.
const SourceAutomation = "automation"

type sourceKey struct{}

// WithSource tags writes made with ctx through Update; OnCommit sees the tag as Author.Source.
func WithSource(ctx context.Context, source string) context.Context {
	return context.WithValue(ctx, sourceKey{}, source)
}

func sourceOf(ctx context.Context) string {
	s, _ := ctx.Value(sourceKey{}).(string)
	return s
}
