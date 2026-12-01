package enginePerformanceImpl

import (
	"testing"

	domainContext "github.com/wensboy/lightpc/backend/domain/context"
	domainEngine "github.com/wensboy/lightpc/backend/domain/engine"
	enginePerformance "github.com/wensboy/lightpc/backend/domain/engine/performance"
)

// stubCollector records what the engine asked of it.
type stubCollector struct {
	group   enginePerformance.Group
	started int
	stopped int
	restart int
	fail    bool
}

func (s *stubCollector) Group() enginePerformance.Group { return s.group }

func (s *stubCollector) Start() error {
	if s.fail {
		return errStart
	}
	s.started++
	return nil
}

func (s *stubCollector) Collect() ([]enginePerformance.Sample, error) {
	return []enginePerformance.Sample{{Group: s.group, Name: "reading", Value: 1.0}}, nil
}

func (s *stubCollector) History() ([][]enginePerformance.Sample, error) {
	return [][]enginePerformance.Sample{{{Group: s.group, Name: "reading", Value: 1.0}}}, nil
}

func (s *stubCollector) Stop() error {
	s.stopped++
	return nil
}

func (s *stubCollector) Restart() { s.restart++ }

// errStart stands in for a producer that refuses to begin.
var errStart = &startError{}

type startError struct{}

func (e *startError) Error() string { return "cannot start" }

func engineContext(t *testing.T) domainEngine.EngineContext {
	t.Helper()
	return domainEngine.EngineContext{
		AppCtx: &domainContext.AppContext{Context: t.Context(), ErrorContext: domainContext.ErrorContext{}},
	}
}

func TestRegisterRefusesASecondCollector(t *testing.T) {
	engine := NewPerformance()
	if err := engine.Register(&stubCollector{group: enginePerformance.GroupCPU}); err != nil {
		t.Fatal(err)
	}
	if err := engine.Register(&stubCollector{group: enginePerformance.GroupCPU}); err == nil {
		t.Fatal("two collectors for one group must be refused")
	}
}

func TestRegisterRefusesWhileRunning(t *testing.T) {
	// A producer added to a running engine would start sampling outside the lifecycle the engine just reported.
	engine := NewPerformance()
	if err := engine.Init(engineContext(t)); err != nil {
		t.Fatal(err)
	}
	if err := engine.Ready(); err != nil {
		t.Fatal(err)
	}
	if err := engine.Start(); err != nil {
		t.Fatal(err)
	}
	if err := engine.Register(&stubCollector{group: enginePerformance.GroupCPU}); err == nil {
		t.Fatal("registration must be refused once running")
	}
}

func TestStartAndStopDriveEveryCollector(t *testing.T) {
	engine := NewPerformance()
	cpu := &stubCollector{group: enginePerformance.GroupCPU}
	mem := &stubCollector{group: enginePerformance.GroupMem}
	for _, collector := range []*stubCollector{cpu, mem} {
		if err := engine.Register(collector); err != nil {
			t.Fatal(err)
		}
	}
	if err := engine.Init(engineContext(t)); err != nil {
		t.Fatal(err)
	}
	if err := engine.Ready(); err != nil {
		t.Fatal(err)
	}

	if err := engine.Start(); err != nil {
		t.Fatal(err)
	}
	if cpu.started != 1 || mem.started != 1 {
		t.Fatalf("started = %d, %d", cpu.started, mem.started)
	}

	if err := engine.Stop(); err != nil {
		t.Fatal(err)
	}
	if cpu.stopped != 1 || mem.stopped != 1 {
		t.Fatalf("stopped = %d, %d", cpu.stopped, mem.stopped)
	}
}

func TestAProducerThatRefusesDoesNotStopTheOthers(t *testing.T) {
	// A missing group shows as an empty panel, which is a smaller problem than an application that will not run.
	engine := NewPerformance()
	broken := &stubCollector{group: enginePerformance.GroupCPU, fail: true}
	working := &stubCollector{group: enginePerformance.GroupMem}
	for _, collector := range []*stubCollector{broken, working} {
		if err := engine.Register(collector); err != nil {
			t.Fatal(err)
		}
	}
	if err := engine.Init(engineContext(t)); err != nil {
		t.Fatal(err)
	}
	if err := engine.Ready(); err != nil {
		t.Fatal(err)
	}

	if err := engine.Start(); err != nil {
		t.Fatal(err)
	}
	if working.started != 1 {
		t.Fatalf("started = %d", working.started)
	}
	if state := engine.State(); state != domainEngine.EngineRunning {
		t.Fatalf("state = %v", state)
	}
}

func TestCollectorAnswersTheProducerForAGroup(t *testing.T) {
	engine := NewPerformance()
	cpu := &stubCollector{group: enginePerformance.GroupCPU}
	if err := engine.Register(cpu); err != nil {
		t.Fatal(err)
	}

	if found, ok := engine.Collector(enginePerformance.GroupCPU); !ok || found != cpu {
		t.Fatalf("collector = %v, %v", found, ok)
	}
	if _, ok := engine.Collector(enginePerformance.GroupNet); ok {
		t.Fatal("a group with no producer must report none")
	}
}

func TestRestartResetsEveryCollector(t *testing.T) {
	engine := NewPerformance()
	collector := &stubCollector{group: enginePerformance.GroupCPU}
	if err := engine.Register(collector); err != nil {
		t.Fatal(err)
	}
	if err := engine.Init(engineContext(t)); err != nil {
		t.Fatal(err)
	}
	if err := engine.Ready(); err != nil {
		t.Fatal(err)
	}

	if err := engine.Restart(); err != nil {
		t.Fatal(err)
	}
	if collector.restart != 1 {
		t.Fatalf("restart = %d", collector.restart)
	}
	if collector.started != 1 {
		t.Fatalf("started = %d", collector.started)
	}
}
