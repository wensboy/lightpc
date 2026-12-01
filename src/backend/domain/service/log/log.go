package serviceLog

import "context"

// LogClient is the surface the front end depends on.
type LogClient interface {
	// Listeners returns every source the service can read, ordered by name.
	Listeners() ([]ListenerDto, error)
	// Groups returns every group one source has produced records for, ordered by name.
	Groups(listener string) ([]GroupDto, error)
	// Records returns the records of one source from its boundary onwards, oldest first.
	Records(query LogQueryDto) (LogRecordsDto, error)
	// Clear moves the boundary of one source to now, so a later read starts after the records just shown.
	Clear(listener string) error
	// SetFilter stores the parameters the filters read on the next call.
	SetFilter(params FilterParamsDto) error
}

// Listener is one log source.
//
// A source hides how its records are produced: reading from a table, draining a buffer or tailing a file are all
// the same to the service, which only asks for what came after an instant.
type Listener interface {
	// Name is the identifier the interface selects.
	Name() string
	// Title is the label rendered in the picker.
	Title() string
	// Records returns the records strictly after since, oldest first, at most limit of them.
	Records(ctx context.Context, since int64, limit int) ([]LogRecordDto, error)
}

// Filter narrows a record list, keeping the order of what survives.
//
// Settings live inside the implementation: nothing outside decides what a filter's parameters mean, which is what keeps
// one filter invisible to the others.
type Filter interface {
	// Name identifies the step in a log line; it is not part of the contract with the interface.
	Name() string
	// Apply returns the records that pass, in their original order.
	Apply(records []LogRecordDto) []LogRecordDto
}
