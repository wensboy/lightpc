package perf

import (
	"fmt"
	"os"
	"sync"

	"github.com/shirou/gopsutil/v4/net"
	"github.com/shirou/gopsutil/v4/process"
	enginePerformance "github.com/wensboy/lightpc/backend/domain/engine/performance"
)

// NetTraffic is the bytes the machine has sent and received across every interface.
type NetTraffic struct {
	Received float64 `json:"received"`
	Sent     float64 `json:"sent"`
}

// Protocols is how many sockets the machine holds, by transport.
type Protocols struct {
	TCP float64 `json:"tcp"`
	UDP float64 `json:"udp"`
}

// Network reports the connections this process holds and the traffic the machine moves.
//
// Connections come from the process; bytes and protocols come from the machine, because the platform does not attribute
// either to a process without privileged hooks. The names say which is which, so the panel can label them honestly.
// NetSample is what one tick measures for the group.
type NetSample struct {
	Traffic     NetTraffic
	Connections float64
	Protocols   Protocols
}

type Network struct {
	// keep lists the readings this collector may hand over. A nil set means the document narrowed nothing.
	keep map[string]struct {
	}
	window *WindowCollector[NetSample]

	mu      sync.Mutex
	pid     int32
	process *process.Process
}

// NewNetwork builds the collector for the calling process and starts its window.
// NewNetwork builds the collector for the calling process. Nothing is sampled until Start.
func NewNetwork() *Network {
	return &Network{pid: int32(os.Getpid())}
}

// WithKeep sets the readings this collector hands over. A nil set keeps everything.
func (n *Network) WithKeep(keep map[string]struct{}) *Network {
	n.keep = keep
	return n
}

// WithWindow sets the sampling shape. Zero values keep the package defaults.
func (n *Network) WithWindow(options WindowOptions) *Network {
	n.window = applyWindow(options, NewWindowCollector[NetSample]().WithYield(n.yield))
	return n
}

// Start implements enginePerformance.Collector: the window begins sampling.
func (n *Network) Start() error {
	if n.window == nil {
		n.window = NewWindowCollector[NetSample]().WithYield(n.yield)
	}
	if err := n.window.Start(); err != nil {
		return fmt.Errorf("performance network window: %w", err)
	}
	return nil
}

// Stop implements enginePerformance.Collector: the window stops and drops what it held.
func (n *Network) Stop() error {
	if n.window == nil {
		return nil
	}
	return n.window.Stop()
}

// Group implements enginePerformance.Collector.
func (n *Network) Group() enginePerformance.Group { return enginePerformance.GroupNet }

// Collect implements enginePerformance.Collector.
func (n *Network) Collect() ([]enginePerformance.Sample, error) {
	sample, found := n.window.Latest()
	if !found {
		return nil, nil
	}
	return n.restrict(n.readings(sample)), nil
}

// yield takes one reading of the process's connections and the machine's traffic.
func (n *Network) yield() (NetSample, error) {
	handle, err := n.handle()
	if err != nil {
		return NetSample{}, err
	}

	connections, err := handle.Connections()
	if err != nil {
		return NetSample{}, fmt.Errorf("net connections: %w", err)
	}

	// One sum over all interfaces: a per-interface breakdown is a different view, and the switcher already narrows to
	// the group before the panel has to choose what to draw.
	interfaces, err := net.IOCounters(false)
	if err != nil {
		return NetSample{}, fmt.Errorf("net io counters: %w", err)
	}
	var received, sent float64
	for _, entry := range interfaces {
		received += float64(entry.BytesRecv)
		sent += float64(entry.BytesSent)
	}

	// The per-protocol counters are optional in the platform's answer: a kernel built without them returns nothing, and
	// that is a zero, not a failure.
	protocolCounters, err := net.ProtoCounters(nil)
	if err != nil {
		return NetSample{}, fmt.Errorf("net protocols: %w", err)
	}
	var tcp, udp float64
	for _, entry := range protocolCounters {
		switch entry.Protocol {
		case "tcp":
			tcp += float64(entry.Stats["CurrEstab"])
		case "udp":
			udp += float64(entry.Stats["InDatagrams"])
		}
	}

	return NetSample{
		Traffic:     NetTraffic{Received: received, Sent: sent},
		Connections: float64(len(connections)),
		Protocols:   Protocols{TCP: tcp, UDP: udp},
	}, nil
}

// History implements enginePerformance.Collector: every reading the window still holds, oldest first.
func (n *Network) History() ([][]enginePerformance.Sample, error) {
	window, err := n.window.Collect()
	if err != nil {
		return nil, err
	}
	turns := make([][]enginePerformance.Sample, 0, len(window))
	for _, sample := range window {
		turns = append(turns, n.restrict(n.readings(sample)))
	}
	return turns, nil
}

// readings turns one measured sample into the named readings the group publishes.
func (n *Network) readings(sample NetSample) []enginePerformance.Sample {
	return []enginePerformance.Sample{
		{Group: enginePerformance.GroupNet, Name: enginePerformance.NameNetIOCounters, Value: sample.Traffic},
		{Group: enginePerformance.GroupNet, Name: enginePerformance.NameNetConnections, Value: sample.Connections},
		{Group: enginePerformance.GroupNet, Name: enginePerformance.NameNetProtocols, Value: sample.Protocols},
	}
}

// restrict applies the document's list to one read.
func (n *Network) restrict(samples []enginePerformance.Sample) []enginePerformance.Sample {
	return keepReadings(n.keep, samples)
}

// Restart implements enginePerformance.Collector: it forgets the handle so a stale one is not reused.
func (n *Network) Restart() {
	n.mu.Lock()
	n.process = nil
	n.mu.Unlock()
	_ = n.window.Restart()
}

// handle returns the process handle, creating it on first use.
func (n *Network) handle() (*process.Process, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.process != nil {
		return n.process, nil
	}
	created, err := process.NewProcess(n.pid)
	if err != nil {
		return nil, fmt.Errorf("open process %d: %w", n.pid, err)
	}
	n.process = created
	return created, nil
}
