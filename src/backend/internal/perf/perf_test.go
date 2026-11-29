package perf

import (
	"testing"

	enginePerformance "github.com/wensboy/lightpc/backend/domain/engine/performance"
)

// shipped lists every collector this build can produce, paired with the group it reports.
//
// The assembly lives in the bootstrap now, so the test names them itself: a collector added to the build without being
// added here shows up as a missing group rather than as a silently untested one.
func shipped(keep map[string]struct{}) []enginePerformance.Collector {
	return []enginePerformance.Collector{
		NewCPU().WithKeep(keep).WithWindow(WindowOptions{}),
		NewMemory().WithKeep(keep).WithWindow(WindowOptions{}),
		NewDisk().WithKeep(keep).WithWindow(WindowOptions{}),
		NewNetwork().WithKeep(keep).WithWindow(WindowOptions{}),
	}
}

// TestShippedCollectorsAnswer runs every collector once.
//
// It is a smoke test rather than a measurement: the point is that each one reaches the operating system, comes back with
// named readings and does not panic on a machine missing the thing it looks for. A container without swap, a process
// without a working directory - those are the cases this catches.
func TestShippedCollectorsAnswer(t *testing.T) {
	collectors := shipped(nil)
	groups := make(map[enginePerformance.Group]bool, len(collectors))

	for _, collector := range collectors {
		group := collector.Group()
		groups[group] = true

		// The engine starts the collectors, so the test does the same thing the engine does before reading them.
		if err := collector.Start(); err != nil {
			t.Fatalf("%s: %v", group, err)
		}
		defer func() { _ = collector.Stop() }()

		samples, err := collector.Collect()
		if err != nil {
			t.Fatalf("%s: %v", group, err)
		}
		if len(samples) == 0 {
			t.Fatalf("%s returned no readings", group)
		}
		for _, sample := range samples {
			if sample.Name == "" {
				t.Fatalf("%s returned an unnamed reading: %+v", group, sample)
			}
			if sample.Group != group {
				t.Fatalf("%s labelled a reading as %s", group, sample.Group)
			}
		}
	}

	if len(groups) != len(collectors) {
		t.Fatalf("two collectors report the same group: %+v", groups)
	}
}

// TestEveryShippedReadingIsNamed checks the two sides of a name agree.
//
// The document lists readings by name, the constants spell them, and the collector emits them. A constant nobody emits
// would look enabled in the document and never appear; a reading emitted under a name the document cannot spell could
// never be turned off.
func TestEveryShippedReadingIsNamed(t *testing.T) {
	declared := make(map[string]bool)
	for _, collector := range shipped(nil) {
		for _, name := range enginePerformance.NamesOf(collector.Group()) {
			declared[name] = true
		}
	}

	for _, collector := range shipped(nil) {
		if err := collector.Start(); err != nil {
			t.Fatalf("%s: %v", collector.Group(), err)
		}
		defer func() { _ = collector.Stop() }()

		samples, err := collector.Collect()
		if err != nil {
			t.Fatalf("%s: %v", collector.Group(), err)
		}
		for _, sample := range samples {
			if !declared[sample.Name] {
				t.Fatalf("%s emits %q, which no constant declares", sample.Group, sample.Name)
			}
		}
	}
}

// TestKeepNarrowsWhatIsHandedOver checks the filter, which is the only place a document's list takes effect.
func TestKeepNarrowsWhatIsHandedOver(t *testing.T) {
	keep := map[string]struct{}{enginePerformance.NameCPUPercent: {}}
	collector := NewCPU().WithKeep(keep).WithWindow(WindowOptions{})
	if err := collector.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = collector.Stop() }()

	samples, err := collector.Collect()
	if err != nil {
		t.Fatal(err)
	}
	if len(samples) != 1 || samples[0].Name != enginePerformance.NameCPUPercent {
		t.Fatalf("samples = %+v", samples)
	}

	// A nil set is a document that narrowed nothing, which has to mean everything rather than nothing.
	unfiltered := NewCPU().WithWindow(WindowOptions{})
	if err := unfiltered.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = unfiltered.Stop() }()
	all, err := unfiltered.Collect()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != len(enginePerformance.NamesOf(enginePerformance.GroupCPU)) {
		t.Fatalf("samples = %+v", all)
	}
}

// TestCompositeReadingsKeepTheirShape checks the readings the panel splits into fields.
//
// The interface formats those by reading a field, not by printing the value: a collector that flattened one of them to a
// number would leave the panel with nothing to read and a row of N/A.
func TestCompositeReadingsKeepTheirShape(t *testing.T) {
	composite := map[string]bool{
		enginePerformance.NameCPUTimes:        true,
		enginePerformance.NameCPUTimesPercent: true,
		enginePerformance.NameDiskIOCounters:  true,
		enginePerformance.NameNetIOCounters:   true,
		enginePerformance.NameNetProtocols:    true,
	}

	for _, collector := range shipped(nil) {
		if err := collector.Start(); err != nil {
			t.Fatalf("%s: %v", collector.Group(), err)
		}
		samples, err := collector.Collect()
		if err != nil {
			t.Fatalf("%s: %v", collector.Group(), err)
		}
		for _, sample := range samples {
			if !composite[sample.Name] {
				continue
			}
			if _, isNumber := sample.Value.(float64); isNumber {
				t.Fatalf("%q is a number, but the interface reads fields from it", sample.Name)
			}
			if sample.Value == nil {
				t.Fatalf("%q carries no value", sample.Name)
			}
		}
		_ = collector.Stop()
	}
}
