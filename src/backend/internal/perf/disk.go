package perf

import (
	"fmt"

	"github.com/shirou/gopsutil/v4/disk"
	enginePerformance "github.com/wensboy/lightpc/backend/domain/engine/performance"
)

// DiskTraffic is the bytes the machine has read and written across every device.
type DiskTraffic struct {
	Read    float64 `json:"read"`
	Written float64 `json:"written"`
}

// DiskSample is what one tick measures for the group.
type DiskSample struct {
	Traffic DiskTraffic
}

// Disk reports the traffic the machine's devices carry.
//
// It reads the machine rather than the process: the platform does not attribute block device traffic to a process without
// privileged hooks, so a per process figure is not something this collector could honestly produce. The counters are
// cumulative, which is what the panel shows: a rate is the difference between two readings, and the window holds them.
type Disk struct {
	keep   map[string]struct{}
	window *WindowCollector[DiskSample]
}

// NewDisk builds the collector. Nothing is sampled until Start.
func NewDisk() *Disk {
	return &Disk{}
}

// WithKeep sets the readings this collector hands over. A nil set keeps everything.
func (d *Disk) WithKeep(keep map[string]struct{}) *Disk {
	d.keep = keep
	return d
}

// WithWindow sets the sampling shape. Zero values keep the package defaults.
func (d *Disk) WithWindow(options WindowOptions) *Disk {
	d.window = applyWindow(options, NewWindowCollector[DiskSample]().WithYield(d.yield))
	return d
}

// Start implements enginePerformance.Collector: the window begins sampling.
func (d *Disk) Start() error {
	if d.window == nil {
		d.window = NewWindowCollector[DiskSample]().WithYield(d.yield)
	}
	if err := d.window.Start(); err != nil {
		return fmt.Errorf("performance disk window: %w", err)
	}
	return nil
}

// Stop implements enginePerformance.Collector: the window stops and drops what it held.
func (d *Disk) Stop() error {
	if d.window == nil {
		return nil
	}
	return d.window.Stop()
}

// Group implements enginePerformance.Collector.
func (d *Disk) Group() enginePerformance.Group { return enginePerformance.GroupDisk }

// Collect implements enginePerformance.Collector.
func (d *Disk) Collect() ([]enginePerformance.Sample, error) {
	sample, found := d.window.Latest()
	if !found {
		return nil, nil
	}
	return d.restrict(d.readings(sample)), nil
}

// History implements enginePerformance.Collector: every reading the window still holds, oldest first.
func (d *Disk) History() ([][]enginePerformance.Sample, error) {
	window, err := d.window.Collect()
	if err != nil {
		return nil, err
	}
	turns := make([][]enginePerformance.Sample, 0, len(window))
	for _, sample := range window {
		turns = append(turns, d.restrict(d.readings(sample)))
	}
	return turns, nil
}

// readings turns one measured sample into the named readings the group publishes.
func (d *Disk) readings(sample DiskSample) []enginePerformance.Sample {
	return []enginePerformance.Sample{
		{Group: enginePerformance.GroupDisk, Name: enginePerformance.NameDiskIOCounters, Value: sample.Traffic},
	}
}

// restrict applies the document's list to one read.
func (d *Disk) restrict(samples []enginePerformance.Sample) []enginePerformance.Sample {
	return keepReadings(d.keep, samples)
}

// Restart implements enginePerformance.Collector: the window forgets its readings and samples again.
func (d *Disk) Restart() {
	_ = d.window.Restart()
}

// yield takes one reading of the device counters.
func (d *Disk) yield() (DiskSample, error) {
	counters, err := disk.IOCounters()
	if err != nil {
		return DiskSample{}, fmt.Errorf("disk io counters: %w", err)
	}

	var read, written float64
	for _, counter := range counters {
		read += float64(counter.ReadBytes)
		written += float64(counter.WriteBytes)
	}
	return DiskSample{Traffic: DiskTraffic{Read: read, Written: written}}, nil
}
