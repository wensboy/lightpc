package enginePerformanceImpl

import (
	"fmt"
	"log/slog"
	"sync"

	domainEngine "github.com/wensboy/lightpc/backend/domain/engine"
	enginePerformance "github.com/wensboy/lightpc/backend/domain/engine/performance"
	interError "github.com/wensboy/lightpc/backend/internal/error"
)

var (
	_ domainEngine.Engine      = (*Performance)(nil)
	_ enginePerformance.Client = (*Performance)(nil)
)

// Performance implements the performance engine: a registry of metric collectors and their lifecycle.
//
// It measures nothing and stores nothing. Each collector owns its own window and its own schedule, so a second copy here
// would be a second opinion on what the current value is, and that copy would need a loop duplicating the schedule the
// collector already keeps. What the engine does own is the answer to "which producers exist", which is the question a
// caller cannot answer on its own.
type Performance struct {
	mu         sync.RWMutex
	collectors map[enginePerformance.Group]enginePerformance.Collector
	order      []enginePerformance.Group

	ectx  domainEngine.EngineContext
	state domainEngine.EngineState
}

// NewPerformance builds a Performance.
func NewPerformance() *Performance {
	return &Performance{
		collectors: map[enginePerformance.Group]enginePerformance.Collector{},
		order:      make([]enginePerformance.Group, 0, 4),
		state:      domainEngine.EnginePending,
	}
}

// Resource implements domainEngine.Engine.
//
// Nothing is addressable by key yet, so every lookup misses. The method exists so a caller can ask without knowing
// which engine holds what; when one of them does hold addresses, only that implementation changes.
func (p *Performance) Resource(key string) (any, bool) {
	return nil, false
}

// Group implements domainEngine.Engine.
func (p *Performance) Group() string { return domainEngine.GroupPerformance }

// Name implements domainEngine.Engine.
func (p *Performance) Name() string { return domainEngine.NamePerformance }

// Deps implements domainEngine.Engine: the engine reads the machine and depends on nothing.
func (p *Performance) Deps() []string { return nil }

// State implements domainEngine.Engine.
func (p *Performance) State() domainEngine.EngineState {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.state
}

// Init implements domainEngine.Engine.
func (p *Performance) Init(eCtx domainEngine.EngineContext) error {
	if eCtx.AppCtx != nil {
		interError.RegisterAll(eCtx.AppCtx.ErrorContext, enginePerformance.Errors...)
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	p.ectx = eCtx
	p.state = domainEngine.EngineInit
	return nil
}

// Ready implements domainEngine.Engine: it reports whether any collector was registered.
//
// An engine with no producers answers ready with a warning: nothing is configured to fail, and the panel shows its empty
// state rather than an error.
func (p *Performance) Ready() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.collectors) == 0 {
		slog.Default().Warn("performance engine has no collectors")
	}
	p.state = domainEngine.EngineReady
	return nil
}

// Start implements domainEngine.Engine: it starts every registered collector.
//
// The engine holds no loop of its own, so "running" means the producers are running. A collector that refuses is reported
// and skipped: the others still answer, and a missing group is a smaller problem than a failed launch.
func (p *Performance) Start() error {
	p.mu.Lock()
	if p.state == domainEngine.EngineRunning {
		p.mu.Unlock()
		return nil
	}
	if p.state != domainEngine.EngineReady {
		state := p.state
		p.mu.Unlock()
		return interError.Retrieve(enginePerformance.ErrKeyNotReady).
			Wrap(fmt.Errorf("performance engine is %s", state))
	}
	collectors := p.collected()
	p.state = domainEngine.EngineRunning
	p.mu.Unlock()

	for group, collector := range collectors {
		if err := collector.Start(); err != nil {
			slog.Default().Warn("performance collector failed to start", "group", "performance", "group", group, "err", err)
		}
	}

	// The line a reader looks for when the panel stays empty: it says the producers started, so a missing group is told
	// apart from an engine that never ran.
	slog.Default().Warn("performance engine ready", "group", "performance", "groups", len(collectors))
	return nil
}

// Stop implements domainEngine.Engine: it stops every collector and lets each drop what it held.
func (p *Performance) Stop() error {
	p.mu.Lock()
	p.state = domainEngine.EngineStopped
	collectors := p.collected()
	p.mu.Unlock()

	for group, collector := range collectors {
		if err := collector.Stop(); err != nil {
			slog.Default().Warn("performance collector failed to stop", "group", "performance", "group", group, "err", err)
		}
	}
	return nil
}

// Restart implements domainEngine.Engine: it stops everything, lets each collector drop what it cached, and starts again.
func (p *Performance) Restart() error {
	if err := p.Stop(); err != nil {
		return err
	}

	p.mu.RLock()
	collectors := make([]enginePerformance.Collector, 0, len(p.collectors))
	for _, collector := range p.collectors {
		collectors = append(collectors, collector)
	}
	p.mu.RUnlock()

	for _, collector := range collectors {
		collector.Restart()
	}

	// Stop left the state at stopped; a restart has to pass back through ready before Start will take it.
	p.mu.Lock()
	p.state = domainEngine.EngineReady
	p.mu.Unlock()
	return p.Start()
}

// Register implements enginePerformance.Client.
//
// It refuses a second collector for the same group rather than replacing the first: two producers writing the same group
// would make the panel's numbers depend on registration order.
func (p *Performance) Register(collector enginePerformance.Collector) error {
	if collector == nil {
		return interError.Retrieve(enginePerformance.ErrKeyInvalidCollector).
			Wrap(fmt.Errorf("collector is nil"))
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.state == domainEngine.EngineRunning {
		return interError.Retrieve(enginePerformance.ErrKeyInvalidCollector).
			Wrap(fmt.Errorf("register %s: the engine is already running", collector.Group()))
	}

	group := collector.Group()
	if _, found := p.collectors[group]; found {
		return interError.Retrieve(enginePerformance.ErrKeyInvalidCollector).
			Wrap(fmt.Errorf("register %s: a collector is already registered", group))
	}
	p.collectors[group] = collector
	p.order = append(p.order, group)
	return nil
}

// Groups implements enginePerformance.Client: registration order, so the interface lists groups in the order the document
// named them.
func (p *Performance) Groups() []enginePerformance.Group {
	p.mu.RLock()
	defer p.mu.RUnlock()
	groups := make([]enginePerformance.Group, len(p.order))
	copy(groups, p.order)
	return groups
}

// Collector implements enginePerformance.Client.
//
// The second answer separates "no producer for this group" from "a producer that has not measured yet", which are two
// different things for a caller to report.
func (p *Performance) Collector(group enginePerformance.Group) (enginePerformance.Collector, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	collector, found := p.collectors[group]
	return collector, found
}

// collected copies the registry so lifecycle calls happen outside the lock: a collector's Start may take long enough
// that holding the lock would block a read.
//
// The caller holds the lock. Taking it here as well would deadlock under a write lock, since RWMutex is not reentrant.
func (p *Performance) collected() map[enginePerformance.Group]enginePerformance.Collector {
	collectors := make(map[enginePerformance.Group]enginePerformance.Collector, len(p.collectors))
	for group, collector := range p.collectors {
		collectors[group] = collector
	}
	return collectors
}
