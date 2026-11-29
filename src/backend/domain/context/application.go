package context

import "context"

// AppContext gathers what the application needs; the runtime holds one and hands it down.
type AppContext struct {
	context.Context
	EmbedContext
	ConfigContext
	ErrorContext
}
