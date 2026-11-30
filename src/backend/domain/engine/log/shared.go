package engineLog

import (
	"encoding/json"

	domainEngine "github.com/wensboy/lightpc/backend/domain/engine"
	interError "github.com/wensboy/lightpc/backend/internal/error"
)

const (
	// EntriesKey is the configuration path every log engine reads its entries from.
	EntriesKey = "default.runtime.engines.log"

	// Sub-groups of EntriesKey. Each names one engine, and the entry list lives directly under it.
	SubDirect  = "direct"
	SubFanout  = "fanout"
	SubPattern = "pattern"

	// ErrKeyInvalidItem reports a configured item without a name or without any usable output.
	ErrKeyInvalidItem = "error::engine.log::invalid_item"
	// ErrKeyHandlerFailed reports an output whose handler could not be created.
	ErrKeyHandlerFailed = "error::engine.log::handler_failed"

	// Errors lists every log error published when a log engine initialises.
	// Kind is resolved from the application error context at registration time.
	// ErrKeyNotReady reports a start on an engine that is not ready.
	ErrKeyNotReady = "error::engine.log::not_ready"
)

var Errors = []interError.Option{
	{Key: ErrKeyNotReady, Code: interError.ErrCodeOpFailed, Msg: "log: engine is not ready"},
	{Key: ErrKeyInvalidItem, Code: interError.ErrCodeInvalidParam, Msg: "log: invalid item"},
	{Key: ErrKeyHandlerFailed, Code: interError.ErrCodeOpFailed, Msg: "log: handler creation failed"},
}

type LogClient struct {
	Direct  DirectLog
	Fanout  FanoutLog
	Pattern PatternLog
}

// LogHookContext is what a log hook may inspect between the engine phases. All three log engines share the
// same shape: they differ in how a record is routed, not in what they need to prepare.
type LogHookContext struct {
	// LogEntries lists the configured entries of the group, in configuration order.
	LogEntries []LogEntry
	// EngineContext is the context the engine was initialised with.
	EngineContext domainEngine.EngineContext
}

// DirectHookContext is the direct log engine's hook context.
type DirectHookContext = LogHookContext

// FanoutHookContext is the fanout log engine's hook context.
type FanoutHookContext = LogHookContext

// PatternHookContext is the pattern log engine's hook context.
type PatternHookContext = LogHookContext

// The structures below map runtime.engines.log completely.
type LogSerializer struct {
	Type         string `json:"type"`
	EnableSource bool   `json:"enableSource"`
}

// Item is one entry of a sub group.
type LogEntry struct {
	Name    string `json:"name"`
	Level   string `json:"level"`
	Handler string `json:"handler"`
	// The sub group decides singular against plural; the handler name decides which shape.
	Output json.RawMessage `json:"output"`
}

// Console is the terminal output.
type ConsoleOutput struct {
	Serializer LogSerializer `json:"serializer"`
	// Out is stdout or stderr.
	Path string `json:"path"`
}

// File is the file output.
type FileOutput struct {
	Serializer LogSerializer `json:"serializer"`
	// Path is a resolvable local path.
	Path string `json:"path"`
	Mode string `json:"mode"`
}

// Database is the database output.
type DatabaseOutput struct {
	Serializer LogSerializer `json:"serializer"`
	// Name is a registered store.db key.
	Path string `json:"path"`
}

// Config maps runtime.engines.log completely: one list per sub-group, each entry describing where its records go.
//
// Direct writes to exactly one sink, fanout and pattern to every sink they name. The type is the same because the
// document uses the same shape; only the arity of output differs, which is why it stays a raw message here.
type Config struct {
	Direct  []LogEntry `json:"direct"`
	Fanout  []LogEntry `json:"fanout"`
	Pattern []LogEntry `json:"pattern"`
}

// Entries returns the entries of one sub-group, dropping the ones a caller could not address.
//
// It is a conversion, not a read: the config already holds the decoded lists, and this only picks one and removes the
// entries without a name. A missing sub-group yields an empty slice rather than nil, so a caller can range over it.
func (c Config) Entries(sub string) []LogEntry {
	var listed []LogEntry
	switch sub {
	case SubDirect:
		listed = c.Direct
	case SubFanout:
		listed = c.Fanout
	case SubPattern:
		listed = c.Pattern
	default:
		return []LogEntry{}
	}

	kept := make([]LogEntry, 0, len(listed))
	for _, entry := range listed {
		if entry.Name == "" {
			continue
		}
		kept = append(kept, entry)
	}
	return kept
}
