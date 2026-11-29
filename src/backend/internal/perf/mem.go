package perf

import (
	"fmt"
	"os"
	"sync"

	"github.com/shirou/gopsutil/v4/process"
	enginePerformance "github.com/wensboy/lightpc/backend/domain/engine/performance"
)

// MemSample is what one tick measures for the group.
type MemSample struct {
	// Percent is what the process occupies of the machine's memory.
	Percent float64
	// RSS is the resident set: the bytes the process actually holds, which is the figure a reader can compare with the
	// percentage and expect to agree.
	RSS float64
	// Swap is the part of the process that has been pushed out to disk.
	Swap float64
}

// Memory reports how much of the machine this process occupies.
//
// It reads the process rather than the system: the panel exists to watch this application, and a machine-wide figure
// would be high for reasons the panel cannot explain.
type Memory struct {
	// keep lists the readings this collector may hand over. A nil set means the document narrowed nothing.
	keep map[string]struct {
	}
	window *WindowCollector[MemSample]

	mu      sync.Mutex
	pid     int32
	process *process.Process
}

// NewMemory builds the collector for the calling process and starts its window.
// NewMemory builds the collector for the calling process. Nothing is sampled until Start.
func NewMemory() *Memory {
	return &Memory{pid: int32(os.Getpid())}
}

// WithKeep sets the readings this collector hands over. A nil set keeps everything.
func (m *Memory) WithKeep(keep map[string]struct{}) *Memory {
	m.keep = keep
	return m
}

// WithWindow sets the sampling shape. Zero values keep the package defaults.
func (m *Memory) WithWindow(options WindowOptions) *Memory {
	m.window = applyWindow(options, NewWindowCollector[MemSample]().WithYield(m.yield))
	return m
}

// Start implements enginePerformance.Collector: the window begins sampling.
func (m *Memory) Start() error {
	if m.window == nil {
		m.window = NewWindowCollector[MemSample]().WithYield(m.yield)
	}
	if err := m.window.Start(); err != nil {
		return fmt.Errorf("performance memory window: %w", err)
	}
	return nil
}

// Stop implements enginePerformance.Collector: the window stops and drops what it held.
func (m *Memory) Stop() error {
	if m.window == nil {
		return nil
	}
	return m.window.Stop()
}

// Group implements enginePerformance.Collector.
func (m *Memory) Group() enginePerformance.Group { return enginePerformance.GroupMem }

// Collect implements enginePerformance.Collector.
func (m *Memory) Collect() ([]enginePerformance.Sample, error) {
	sample, found := m.window.Latest()
	if !found {
		return nil, nil
	}
	return m.restrict(m.readings(sample)), nil
}

// yield takes one reading of the process.
func (m *Memory) yield() (MemSample, error) {
	handle, err := m.handle()
	if err != nil {
		return MemSample{}, err
	}
	percent, err := handle.MemoryPercent()
	if err != nil {
		return MemSample{}, fmt.Errorf("memory percent: %w", err)
	}
	info, err := handle.MemoryInfo()
	if err != nil {
		return MemSample{}, fmt.Errorf("memory info: %w", err)
	}

	// gopsutil answers a float32 for the percentage, unlike every other reading; widening it keeps one shape.
	// Swap is zero on a machine without swap, which is a reading rather than a failure.
	return MemSample{
		Percent: float64(percent),
		RSS:     float64(info.RSS),
		Swap:    float64(info.Swap),
	}, nil
}

// History implements enginePerformance.Collector: every reading the window still holds, oldest first.
func (m *Memory) History() ([][]enginePerformance.Sample, error) {
	window, err := m.window.Collect()
	if err != nil {
		return nil, err
	}
	turns := make([][]enginePerformance.Sample, 0, len(window))
	for _, sample := range window {
		turns = append(turns, m.restrict(m.readings(sample)))
	}
	return turns, nil
}

// readings turns one measured sample into the named readings the group publishes.
func (m *Memory) readings(sample MemSample) []enginePerformance.Sample {
	return []enginePerformance.Sample{
		{Group: enginePerformance.GroupMem, Name: enginePerformance.NameMemoryPercent, Value: sample.Percent},
		{Group: enginePerformance.GroupMem, Name: enginePerformance.NameMemoryRSS, Value: sample.RSS},
		{Group: enginePerformance.GroupMem, Name: enginePerformance.NameMemorySwap, Value: sample.Swap},
	}
}

// restrict applies the document's list to one read.
func (m *Memory) restrict(samples []enginePerformance.Sample) []enginePerformance.Sample {
	return keepReadings(m.keep, samples)
}

// Restart implements enginePerformance.Collector: it forgets the handle so a stale one is not reused.
func (m *Memory) Restart() {
	m.mu.Lock()
	m.process = nil
	m.mu.Unlock()
	_ = m.window.Restart()
}

// handle returns the process handle, creating it on first use.
func (m *Memory) handle() (*process.Process, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.process != nil {
		return m.process, nil
	}
	created, err := process.NewProcess(m.pid)
	if err != nil {
		return nil, fmt.Errorf("open process %d: %w", m.pid, err)
	}
	m.process = created
	return created, nil
}
