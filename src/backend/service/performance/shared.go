package servicePerformanceImpl

import (
	"time"

	enginePerformance "github.com/wensboy/lightpc/backend/domain/engine/performance"
	servicePerformance "github.com/wensboy/lightpc/backend/domain/service/performance"
)

const (
	// refreshKey paces the panel's own re-reads.
	refreshKey = "general.performance.refreshInterval"

	// defaultRefresh is what the panel uses when the document says nothing usable. A refresh that never happens would
	// leave the panel frozen, which reads as a broken collector.
	defaultRefresh = time.Second
)

// shapeMetrics translates readings into what the interface renders.
//
// The index is the identity: a reading no longer carries an id from the engine, and the name within a group is unique, so
// the two together are what a list key needs.
func shapeMetrics(samples []enginePerformance.Sample) []servicePerformance.MetricDto {
	items := make([]servicePerformance.MetricDto, 0, len(samples))
	for index, sample := range samples {
		items = append(items, servicePerformance.MetricDto{
			ID:        uint64(index + 1),
			Group:     servicePerformance.Group(sample.Group),
			Name:      sample.Name,
			Value:     sample.Value,
			Timestamp: sample.Timestamp,
		})
	}
	return items
}
