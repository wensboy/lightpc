package servicePerformance

import interError "github.com/wensboy/lightpc/backend/internal/error"

// Error keys published by the performance service during Init.
const (
	// ErrKeyEngineMissing reports that the performance engine is not ready.
	ErrKeyEngineMissing = "error::service.performance::engine_missing"
	// ErrKeyUnknownGroup reports a read for a group nothing collects.
	ErrKeyUnknownGroup = "error::service.performance::unknown_group"
	// ErrKeySettingMissing reports that the settings engine is not ready, so the refresh pace cannot be read.
	ErrKeySettingMissing = "error::service.performance::setting_missing"
)

// Errors lists every performance error published during Init.
var Errors = []interError.Option{
	{Key: ErrKeyEngineMissing, Code: interError.ErrCodeNotExist, Msg: "performance: engine unavailable"},
	{Key: ErrKeyUnknownGroup, Code: interError.ErrCodeNotExist, Msg: "performance: unknown group"},
	{Key: ErrKeySettingMissing, Code: interError.ErrCodeNotExist, Msg: "performance: settings unavailable"},
}

// Group is the resource a metric belongs to.
//
// It is repeated here rather than imported so this contract does not depend on the engine package: the interface talks
// to the service, and the vocabulary it renders should stand on its own.
type Group string

const (
	GroupCPU  Group = "cpu"
	GroupMem  Group = "mem"
	GroupDisk Group = "disk"
	GroupNet  Group = "net"
)

// Known reports whether the group is one this build can describe.
func (g Group) Known() bool {
	switch g {
	case GroupCPU, GroupMem, GroupDisk, GroupNet:
		return true
	default:
		return false
	}
}

// PerformanceGroupsDto lists the groups that currently have a collector.
//
// The list is the engine's, not the interface's: a group whose collector the document left out is absent here, so the
// switcher cannot offer a view that would always come back empty.
type PerformanceGroupsDto struct {
	Groups []Group `json:"groups"`
}

// MetricDto is one reading.
//
// Value stays unconstrained because a group reports what it measured: a percentage is a number, and a per-device figure
// arrives as a number too, but nothing in this contract should force every future collector into one shape. The name is
// what carries the meaning: the interface decides how to format a reading from it.
type MetricDto struct {
	ID        uint64 `json:"id"`
	Group     Group  `json:"group"`
	Name      string `json:"name"`
	Value     any    `json:"value"`
	Timestamp int64  `json:"timestamp"`
}

// PerformanceSnapshotDto is the answer of one read.
//
// Interval is the interface's refresh period in milliseconds, read from the settings document rather than from the
// collector: the collector samples on its own schedule, and the panel reads that schedule's discrete view. A faster
// refresh would show the same reading twice; a slower one would skip readings the window still holds.
type PerformanceSnapshotDto struct {
	Group    Group       `json:"group"`
	Interval int64       `json:"interval"`
	Items    []MetricDto `json:"items"`
}

// PerformanceHistoryDto is the answer of one window read.
//
// Turns is the readings per tick rather than a flat list: a chart draws one line per name, and flattening would make the
// caller regroup by timestamp before it could plot anything.
type PerformanceHistoryDto struct {
	Group    Group         `json:"group"`
	Interval int64         `json:"interval"`
	Turns    [][]MetricDto `json:"turns"`
}

// PerformanceSnapshotInputDto is what the interface asks for.
type PerformanceSnapshotInputDto struct {
	Group Group `json:"group"`
}
