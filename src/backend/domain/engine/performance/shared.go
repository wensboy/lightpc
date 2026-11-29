// Package performance defines the performance engine contract: the shape of one metric, the collector a producer
// implements and the operations a caller uses to read what has been collected.
package performance

import (
	"strings"
	"time"

	interError "github.com/wensboy/lightpc/backend/internal/error"
)

// Error keys published when the performance engine initialises.
const (
	// ErrKeyInvalidCollector reports a collector that cannot be registered: no group, a duplicate, or a nil value.
	ErrKeyInvalidCollector = "error::engine.performance::invalid_collector"
	// ErrKeyUnknownGroup reports a read for a group nothing collects.
	ErrKeyUnknownGroup = "error::engine.performance::unknown_group"
	// ErrKeyNotReady reports a read before the engine has started, or after it has stopped.
	ErrKeyNotReady = "error::engine.performance::not_ready"
)

// Errors lists every performance error published during Init.
var Errors = []interError.Option{
	{Key: ErrKeyInvalidCollector, Code: interError.ErrCodeInvalidParam, Msg: "performance: invalid collector"},
	{Key: ErrKeyUnknownGroup, Code: interError.ErrCodeNotExist, Msg: "performance: unknown group"},
	{Key: ErrKeyNotReady, Code: interError.ErrCodeOpFailed, Msg: "performance: engine is not ready"},
}

// Group is the resource a metric belongs to. It is what the interface switches between: one group fills one view.
type Group string

const (
	GroupCPU  Group = "cpu"  // processor time and load
	GroupMem  Group = "mem"  // resident and swap footprint
	GroupDisk Group = "disk" // space on the volumes the process touches
	GroupNet  Group = "net"  // connections, protocols and traffic
)

// The readings each group can produce.
//
// They are constants rather than literals at the collector: the document lists which ones to keep, so the two sides have
// to agree on the spelling. A name that exists here but not in the document is simply not collected, which is how a
// build can ship a reading before anyone turns it on.
const (
	NameCPUTimes        = "cpu_times"
	NameCPUPercent      = "cpu_percent"
	NameCPUTimesPercent = "cpu_times_percent"
	NameCPUCores        = "cpu_cores"
	NameCPUThreads      = "cpu_threads"

	NameMemoryPercent = "memory_percent"
	NameMemoryRSS     = "memory_rss"
	NameMemorySwap    = "memory_swap"

	NameDiskIOCounters = "disk_io_counters"

	NameNetIOCounters  = "net_io_counters"
	NameNetConnections = "net_connections"
	NameNetProtocols   = "net_protocols"
)

// NamesOf lists every reading the group can produce, in the order a document is expected to name them.
//
// It answers what exists, not what is enabled: the document says what to keep, and this says what a spelling refers to.
func NamesOf(group Group) []string {
	switch group {
	case GroupCPU:
		return []string{NameCPUTimes, NameCPUPercent, NameCPUTimesPercent, NameCPUCores, NameCPUThreads}
	case GroupMem:
		return []string{NameMemoryPercent, NameMemoryRSS, NameMemorySwap}
	case GroupDisk:
		return []string{NameDiskIOCounters}
	case GroupNet:
		return []string{NameNetIOCounters, NameNetConnections, NameNetProtocols}
	default:
		return nil
	}
}

// Metric is the standard shape of one sample.
//
// The value is generic because a group reports what it actually measured: a percentage is a number, a per-device
// breakdown is a list, and the interface decides how to draw either. The engine moves a metric without inspecting it,
// so the shape stays open at the type level and closed at the field level.
type Metric[T any] struct {
	// ID grows with every sample the engine produces, so a reader can tell a new reading from a repeated one.
	ID uint64 `json:"id"`
	// Timestamp is when the sample was taken, in Unix milliseconds.
	Timestamp int64 `json:"timestamp"`
	// Group is the resource the sample belongs to.
	Group Group `json:"group"`
	// Name is the reading within the group, without the group prefix: "percent" rather than "cpu.percent".
	Name string `json:"name"`
	// Value is what was measured.
	Value T `json:"value"`
}

// Decimal is the shape most collectors produce: one number and its unit implied by the name.
type Decimal = Metric[float64]

// Sample is what the engine stores and hands back, whatever the value holds.
type Sample = Metric[any]

// Collector is the standard producer the engine manages.
//
// Group names the resource once, so the engine can route a read without asking the collector. Collect is called on the
// engine's own schedule: an implementation reads what it was built with and returns, leaving the timing, the buffering
// and the failure handling to the engine.
type Collector interface {
	// Group reports the resource this collector produces.
	Group() Group
	// Start begins producing readings. The engine calls it when its own loop starts, so a collector never samples on
	// behalf of a loop that is not running.
	Start() error
	// Collect returns the group's current readings. An error is retried on the next tick rather than surfaced, because
	// a single failed read is usually a transient one.
	Collect() ([]Sample, error)
	// History returns the readings the collector still holds, oldest first, one entry per sampling tick.
	History() ([][]Sample, error)
	// Stop ends production and drops whatever the collector kept. The engine calls it when its own loop ends.
	Stop() error
	// Restart lets a collector drop whatever it cached before the engine retries it after repeated failures.
	Restart()
}

// Config maps runtime.engines.performance completely.
//
// Two lists rather than one: Collectors names the implementations this document builds and what each one costs, while
// Metrics says which readings to take and by which implementation. Separating them means a reading is turned on or off
// without restating how its window behaves, and a second window shape could serve one group without touching the others.
type Config struct {
	Collectors map[string]CollectorConfig `json:"collectors"`
	Metrics    []MetricConfig             `json:"metrics"`
}

// CollectorConfig is one implementation's settings.
//
// Internal is how often it samples, written as "<number> <unit>". RingCap is how many readings it keeps: the window is a
// ring, so this is its length rather than a limit on how much memory the panel can fill.
type CollectorConfig struct {
	Internal string `json:"internal"`
	RingCap  int    `json:"ringCap"`
}

// MetricConfig is one group's instruction.
//
// Names lists the readings to keep; empty means every reading the group produces, which is how a complete document stays
// short. Collector names the implementation to build it with, so a group can be pointed at a different window later
// without the metric entry changing shape.
type MetricConfig struct {
	Group     string   `json:"group"`
	Names     []string `json:"names"`
	Collector string   `json:"collector"`
}

// CollectorOf returns the implementation settings a metric entry names.
func (c Config) CollectorOf(metric MetricConfig) CollectorConfig {
	return c.Collectors[metric.Collector]
}

// KeepOf returns the readings a metric entry keeps, or nil when it keeps everything.
//
// A set rather than a slice: a collector tests membership once per reading per tick, and a linear scan of a five element
// slice is the kind of small cost that adds up when it runs every second for the life of the process.
func (m MetricConfig) KeepOf() map[string]struct{} {
	if len(m.Names) == 0 {
		return nil
	}
	keep := make(map[string]struct{}, len(m.Names))
	for _, name := range m.Names {
		keep[name] = struct{}{}
	}
	return keep
}

// IntervalDuration reads the sampling interval of one collector.
//
// It answers zero when the text is not a duration, which the bootstrap treats as a setup mistake rather than filling in
// a value of its own.
func (c CollectorConfig) IntervalDuration() time.Duration {
	// The document writes "<number> <unit>" because that is what the settings editor produces; ParseDuration wants the
	// two joined, so the space between them is the only difference to remove.
	joined := strings.Join(strings.Fields(c.Internal), "")
	parsed, err := time.ParseDuration(joined)
	if err != nil || parsed <= 0 {
		return 0
	}
	return parsed
}
