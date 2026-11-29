package context

// ErrorContext maps a code to its kind. It is filled once at start up and only read afterwards.
type ErrorContext map[string]string
