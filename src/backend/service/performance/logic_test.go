package servicePerformanceImpl

import (
	"testing"

	domainContext "github.com/wensboy/lightpc/backend/domain/context"
	domainEngine "github.com/wensboy/lightpc/backend/domain/engine"
	enginePerformance "github.com/wensboy/lightpc/backend/domain/engine/performance"
	domainService "github.com/wensboy/lightpc/backend/domain/service"
	servicePerformance "github.com/wensboy/lightpc/backend/domain/service/performance"
)

// stubCollector answers with whatever it was built with.
type stubCollector struct {
	group   enginePerformance.Group
	samples []enginePerformance.Sample
	turns   [][]enginePerformance.Sample
	failing bool
}

func (s *stubCollector) Group() enginePerformance.Group { return s.group }

func (s *stubCollector) Start() error { return nil }

func (s *stubCollector) Collect() ([]enginePerformance.Sample, error) {
	if s.failing {
		return nil, errRead
	}
	return s.samples, nil
}

func (s *stubCollector) History() ([][]enginePerformance.Sample, error) {
	if s.failing {
		return nil, errRead
	}
	return s.turns, nil
}

func (s *stubCollector) Stop() error { return nil }

func (s *stubCollector) Restart() {}

// stubEngine routes to the collectors it was given.
type stubEngine struct {
	groups     []enginePerformance.Group
	collectors map[enginePerformance.Group]enginePerformance.Collector
}

func (s *stubEngine) Groups() []enginePerformance.Group { return s.groups }

func (s *stubEngine) Register(enginePerformance.Collector) error { return nil }

func (s *stubEngine) Collector(group enginePerformance.Group) (enginePerformance.Collector, bool) {
	collector, found := s.collectors[group]
	return collector, found
}

// errRead stands in for a producer that cannot answer right now.
var errRead = &readError{}

type readError struct{}

func (e *readError) Error() string { return "read failed" }

func newService(engine enginePerformance.Client) *PerformanceService {
	service := NewPerformanceService()
	service.engine = engine
	service.state = domainEngine.EngineRunning
	return service
}

func TestInitFailsWithoutTheEngine(t *testing.T) {
	service := NewPerformanceService()
	err := service.Init(serviceContext(t))
	if err == nil {
		t.Fatal("a missing engine must fail the start up")
	}
	if state := service.State(); state != domainEngine.EngineError {
		t.Fatalf("state = %v", state)
	}
}

func serviceContext(t *testing.T) domainService.ServiceContext {
	t.Helper()
	return domainService.ServiceContext{
		AppCtx:  &domainContext.AppContext{Context: t.Context(), ErrorContext: domainContext.ErrorContext{}},
		Engines: map[string]domainEngine.Engine{},
	}
}

func TestGroupsDropsWhatTheInterfaceCannotDraw(t *testing.T) {
	// The engine may register a group this build has no vocabulary for; offering it would open a panel that always
	// answers with nothing.
	service := newService(&stubEngine{
		groups: []enginePerformance.Group{enginePerformance.GroupCPU, "network", enginePerformance.GroupMem},
	})

	answer, err := service.Groups()
	if err != nil {
		t.Fatal(err)
	}
	if len(answer.Groups) != 2 || answer.Groups[0] != servicePerformance.GroupCPU || answer.Groups[1] != servicePerformance.GroupMem {
		t.Fatalf("groups = %+v", answer.Groups)
	}
}

func TestSnapshotReadsTheCollector(t *testing.T) {
	collector := &stubCollector{
		group: enginePerformance.GroupCPU,
		samples: []enginePerformance.Sample{
			{Group: enginePerformance.GroupCPU, Name: "cpu_percent", Value: 12.5, Timestamp: 1700000000000},
			{Group: enginePerformance.GroupCPU, Name: "cpu_cores", Value: 8.0, Timestamp: 1700000000000},
		},
	}
	service := newService(&stubEngine{
		groups:     []enginePerformance.Group{enginePerformance.GroupCPU},
		collectors: map[enginePerformance.Group]enginePerformance.Collector{enginePerformance.GroupCPU: collector},
	})

	answer, err := service.Snapshot(servicePerformance.PerformanceSnapshotInputDto{Group: servicePerformance.GroupCPU})
	if err != nil {
		t.Fatal(err)
	}
	if answer.Group != servicePerformance.GroupCPU {
		t.Fatalf("group = %q", answer.Group)
	}
	// No document is reachable in this test, so the answer carries the fallback pace rather than zero.
	if answer.Interval != defaultRefresh.Milliseconds() {
		t.Fatalf("interval = %d", answer.Interval)
	}
	if len(answer.Items) != 2 || answer.Items[0].Name != "cpu_percent" {
		t.Fatalf("items = %+v", answer.Items)
	}
}

func TestSnapshotRefusesAGroupThisBuildCannotName(t *testing.T) {
	service := newService(&stubEngine{groups: []enginePerformance.Group{enginePerformance.GroupCPU}})

	if _, err := service.Snapshot(servicePerformance.PerformanceSnapshotInputDto{Group: "network"}); err == nil {
		t.Fatal("an unknown group must be refused")
	}
}

func TestSnapshotAnswersEmptyWhenNothingWasMeasuredYet(t *testing.T) {
	// The first tick has not run: an empty list is the honest answer, and the interface draws its empty state from it.
	collector := &stubCollector{group: enginePerformance.GroupDisk, samples: []enginePerformance.Sample{}}
	service := newService(&stubEngine{
		groups:     []enginePerformance.Group{enginePerformance.GroupDisk},
		collectors: map[enginePerformance.Group]enginePerformance.Collector{enginePerformance.GroupDisk: collector},
	})

	answer, err := service.Snapshot(servicePerformance.PerformanceSnapshotInputDto{Group: servicePerformance.GroupDisk})
	if err != nil {
		t.Fatal(err)
	}
	if answer.Items == nil {
		t.Fatal("items must be an empty list, not nil: nil serialises to null and the front end rejects the payload")
	}
	if len(answer.Items) != 0 {
		t.Fatalf("items = %+v", answer.Items)
	}
}

func TestHistoryKeepsOneEntryPerTick(t *testing.T) {
	collector := &stubCollector{
		group: enginePerformance.GroupMem,
		turns: [][]enginePerformance.Sample{
			{{Group: enginePerformance.GroupMem, Name: "memory_percent", Value: 1.0}},
			{{Group: enginePerformance.GroupMem, Name: "memory_percent", Value: 2.0}},
		},
	}
	service := newService(&stubEngine{
		groups:     []enginePerformance.Group{enginePerformance.GroupMem},
		collectors: map[enginePerformance.Group]enginePerformance.Collector{enginePerformance.GroupMem: collector},
	})

	answer, err := service.History(servicePerformance.PerformanceSnapshotInputDto{Group: servicePerformance.GroupMem})
	if err != nil {
		t.Fatal(err)
	}
	if len(answer.Turns) != 2 {
		t.Fatalf("turns = %+v", answer.Turns)
	}
	// Oldest first, so a chart can plot the slice in order.
	if answer.Turns[0][0].Value != 1.0 || answer.Turns[1][0].Value != 2.0 {
		t.Fatalf("turns = %+v", answer.Turns)
	}
}

func TestHistoryAnswersEmptyWhenTheWindowIsYoung(t *testing.T) {
	collector := &stubCollector{group: enginePerformance.GroupNet, turns: [][]enginePerformance.Sample{}}
	service := newService(&stubEngine{
		groups:     []enginePerformance.Group{enginePerformance.GroupNet},
		collectors: map[enginePerformance.Group]enginePerformance.Collector{enginePerformance.GroupNet: collector},
	})

	answer, err := service.History(servicePerformance.PerformanceSnapshotInputDto{Group: servicePerformance.GroupNet})
	if err != nil {
		t.Fatal(err)
	}
	if answer.Turns == nil {
		t.Fatal("turns must be an empty list, not nil")
	}
}
