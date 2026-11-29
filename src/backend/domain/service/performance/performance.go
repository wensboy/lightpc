// Package performance exposes the metric readings the performance engine collects.
package servicePerformance

// Client is the surface the interface depends on.
//
// There is no history and no subscription: a metric is only meaningful as its newest value, so a reader asks for one
// group and gets what the loop last measured. The interval travels with the answer, which is what lets the interface
// pace itself instead of guessing.
type Client interface {
	// Groups returns the metric groups a collector is registered for, in registration order.
	Groups() (PerformanceGroupsDto, error)
	// Snapshot returns the newest reading of every metric in one group.
	Snapshot(input PerformanceSnapshotInputDto) (PerformanceSnapshotDto, error)
	// History returns the readings the group still holds, oldest first, one entry per sampling tick.
	History(input PerformanceSnapshotInputDto) (PerformanceHistoryDto, error)
}
