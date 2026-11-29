// Package perf implements the metric collectors the performance engine ships with.
//
// The split mirrors the one the log engine uses: the engine manages producers and never measures anything itself, so an
// implementation that reads the operating system lives here, where a caller can swap it for one of its own without
// touching the engine.
package perf

import (
	"fmt"
	"os"
	"runtime"
	"sync"

	"github.com/shirou/gopsutil/v4/process"
	enginePerformance "github.com/wensboy/lightpc/backend/domain/engine/performance"
)

// CPUTimes is the raw processor time a process has used, split by the state it was in.
type CPUTimes struct {
	User   float64 `json:"user"`
	System float64 `json:"system"`
	Total  float64 `json:"total"`
}

// CPUTimesPercent is how the process's processor time divided up over the last interval.
//
// It is the percentage form of CPUTimes, not of the whole machine: the panel watches one process, and a machine-wide
// breakdown would mostly describe everything else running beside it.
type CPUTimesPercent struct {
	User   float64 `json:"user"`
	System float64 `json:"system"`
}

// CPUSample is everything one tick measures for the group.
//
// One struct rather than three windows: the three readings come from the same two calls to the process, and collecting
// them together means the panel cannot show a percentage from one instant beside a total from another.
type CPUSample struct {
	Times CPUTimes
	// Percent is what the process used of the machine's capacity, the figure a reader compares against the cores
	// beside it.
	Percent float64
	// Share splits the process's own time between user and system, which is what tells a busy process from a stuck one.
	Share CPUTimesPercent
	// Cores is what the machine offers, not what the process used: a process is scheduled across whatever is available,
	// and per-core attribution would need sampling every core separately.
	Cores float64
	// Threads is how many operating system threads the process currently holds, the count that explains a sudden rise in
	// processor time.
	Threads float64
}

// CPU reports how much processor time the process uses.
type CPU struct {
	// keep lists the readings this collector hands over. A nil set means the document narrowed nothing, which is the
	// state a document without a metrics block asks for.
	keep   map[string]struct{}
	window *WindowCollector[CPUSample]

	mu       sync.Mutex
	pid      int32
	process  *process.Process
	previous *CPUTimes
}

// NewCPU builds the collector for the calling process and starts its window.
//
// keep is what the document allowed; it travels in rather than being read here, because the collector never touches the
// configuration.
// NewCPU builds the collector for the calling process. Nothing is sampled until Start.
func NewCPU() *CPU {
	return &CPU{pid: int32(os.Getpid())}
}

// WithKeep sets the readings this collector hands over. A nil set keeps everything.
func (c *CPU) WithKeep(keep map[string]struct{}) *CPU {
	c.keep = keep
	return c
}

// WithWindow sets the sampling shape. Zero values keep the package defaults.
func (c *CPU) WithWindow(options WindowOptions) *CPU {
	c.window = applyWindow(options, NewWindowCollector[CPUSample]().WithYield(c.yield))
	return c
}

// Start implements enginePerformance.Collector: the window begins sampling.
func (c *CPU) Start() error {
	if c.window == nil {
		c.window = NewWindowCollector[CPUSample]().WithYield(c.yield)
	}
	if err := c.window.Start(); err != nil {
		return fmt.Errorf("performance cpu window: %w", err)
	}
	return nil
}

// Stop implements enginePerformance.Collector: the window stops and drops what it held.
func (c *CPU) Stop() error {
	if c.window == nil {
		return nil
	}
	return c.window.Stop()
}

// Group implements enginePerformance.Collector.
func (c *CPU) Group() enginePerformance.Group { return enginePerformance.GroupCPU }

// Collect implements enginePerformance.Collector.
//
// It reads the window's newest sample rather than the process: the window already samples on its own interval, so a read
// path that measured here as well would double the syscalls and could report a value no tick produced.
func (c *CPU) Collect() ([]enginePerformance.Sample, error) {
	sample, found := c.window.Latest()
	if !found {
		return nil, nil
	}
	if !found {
		return nil, nil
	}
	return c.restrict(c.readings(sample)), nil
}

// History implements enginePerformance.Collector: every reading the window still holds, oldest first.
func (c *CPU) History() ([][]enginePerformance.Sample, error) {
	window, err := c.window.Collect()
	if err != nil {
		return nil, err
	}
	turns := make([][]enginePerformance.Sample, 0, len(window))
	for _, sample := range window {
		turns = append(turns, c.restrict(c.readings(sample)))
	}
	return turns, nil
}

// readings turns one measured sample into the named readings the group publishes.
func (c *CPU) readings(sample CPUSample) []enginePerformance.Sample {
	return []enginePerformance.Sample{
		// Seconds since the process started, which is a counter rather than a rate: the panel shows the total, and a
		// reader that wants the rate has two readings and their timestamps.
		{Group: enginePerformance.GroupCPU, Name: enginePerformance.NameCPUTimes, Value: sample.Times},
		{Group: enginePerformance.GroupCPU, Name: enginePerformance.NameCPUPercent, Value: sample.Percent},
		{Group: enginePerformance.GroupCPU, Name: enginePerformance.NameCPUTimesPercent, Value: sample.Share},
		{Group: enginePerformance.GroupCPU, Name: enginePerformance.NameCPUCores, Value: sample.Cores},
		{Group: enginePerformance.GroupCPU, Name: enginePerformance.NameCPUThreads, Value: sample.Threads},
	}
}

// restrict applies the document's list to one read.
//
// A method rather than a call at the exit: a collector grows more read paths over time, and the one that forgot the call
// would leak a reading the document turned off. Collect and any single-reading accessor added later both go through here.
func (c *CPU) restrict(samples []enginePerformance.Sample) []enginePerformance.Sample {
	return keepReadings(c.keep, samples)
}

// Restart implements enginePerformance.Collector: the window forgets its readings and the handle goes with them.
func (c *CPU) Restart() {
	c.mu.Lock()
	c.process = nil
	c.previous = nil
	c.mu.Unlock()
	_ = c.window.Restart()
}

// yield takes one reading of the process.
func (c *CPU) yield() (CPUSample, error) {
	handle, err := c.handle()
	if err != nil {
		return CPUSample{}, err
	}

	times, err := handle.Times()
	if err != nil {
		return CPUSample{}, fmt.Errorf("cpu times: %w", err)
	}
	percent, err := handle.Percent(0)
	if err != nil {
		return CPUSample{}, fmt.Errorf("cpu percent: %w", err)
	}

	threads, err := handle.NumThreads()
	if err != nil {
		return CPUSample{}, fmt.Errorf("cpu threads: %w", err)
	}

	current := CPUTimes{User: times.User, System: times.System, Total: times.Total()}
	return CPUSample{
		Times:   current,
		Percent: percent,
		Share:   c.share(current),
		Cores:   float64(runtime.NumCPU()),
		Threads: float64(threads),
	}, nil
}

// share turns two readings into the interval's split between user and system time.
//
// gopsutil offers no per-process breakdown of the interval, so the collector keeps the last reading and subtracts. The
// first call has nothing to compare against and answers zero: a number that came from nowhere would be worse than a
// blank the panel can label as the first tick.
func (c *CPU) share(current CPUTimes) CPUTimesPercent {
	c.mu.Lock()
	previous := c.previous
	c.previous = &current
	c.mu.Unlock()

	if previous == nil {
		return CPUTimesPercent{}
	}

	user := current.User - previous.User
	system := current.System - previous.System
	elapsed := user + system
	if elapsed <= 0 {
		return CPUTimesPercent{}
	}

	return CPUTimesPercent{
		User:   user / elapsed * 100,
		System: system / elapsed * 100,
	}
}

// handle returns the process handle, creating it on first use.
func (c *CPU) handle() (*process.Process, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.process != nil {
		return c.process, nil
	}
	created, err := process.NewProcess(c.pid)
	if err != nil {
		return nil, fmt.Errorf("open process %d: %w", c.pid, err)
	}
	c.process = created
	return created, nil
}
