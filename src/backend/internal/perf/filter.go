package perf

import enginePerformance "github.com/wensboy/lightpc/backend/domain/engine/performance"

// keepReadings drops the readings the document did not name.
//
// It is the single place where a narrowed collector is applied. Filtering rather than skipping the measurement keeps the
// producer complete - a reading that is missing from the panel is then always a document decision, never a code path
// that forgot to compute it - and the surplus work is a handful of syscalls the window already makes in one batch.
func keepReadings(keep map[string]struct{}, samples []enginePerformance.Sample) []enginePerformance.Sample {
	if len(keep) == 0 {
		return samples
	}

	kept := make([]enginePerformance.Sample, 0, len(samples))
	for _, sample := range samples {
		if _, allowed := keep[sample.Name]; allowed {
			kept = append(kept, sample)
		}
	}
	return kept
}
