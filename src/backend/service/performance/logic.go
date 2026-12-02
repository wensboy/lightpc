package servicePerformanceImpl

import (
	"fmt"
	"log/slog"
	"sync"
	"time"

	domainEngine "github.com/wensboy/lightpc/backend/domain/engine"
	enginePerformance "github.com/wensboy/lightpc/backend/domain/engine/performance"
	engineSetting "github.com/wensboy/lightpc/backend/domain/engine/setting"
	domainService "github.com/wensboy/lightpc/backend/domain/service"
	servicePerformance "github.com/wensboy/lightpc/backend/domain/service/performance"
	"github.com/wensboy/lightpc/backend/internal/cast"
	"github.com/wensboy/lightpc/backend/internal/config"
	interError "github.com/wensboy/lightpc/backend/internal/error"
)

var (
	_ domainService.Service     = (*PerformanceService)(nil)
	_ servicePerformance.Client = (*PerformanceService)(nil)
)

// PerformanceService hands the collected metrics to the interface.
//
// It owns no state of its own: the engine keeps the newest reading of every group, and this layer only narrows a read
// to one group and translates the shapes. A copy here would be a second opinion on what the current value is.
type PerformanceService struct {
	mu     sync.RWMutex
	engine enginePerformance.Client
	// resolve reads a setting through the settings engine, so a user override is honoured without this service knowing
	// which layer it came from.
	resolve func(string) (any, bool)
	state   domainEngine.EngineState
}

// NewPerformanceService builds an uninitialised service.
func NewPerformanceService() *PerformanceService {
	return &PerformanceService{state: domainEngine.EnginePending}
}

// Group implements domainService.Service.
func (s *PerformanceService) Group() string { return domainService.GroupPerformance }

// Deps implements domainService.Service: the engine supplies collectors, the settings engine supplies the refresh pace.
func (s *PerformanceService) Deps() []string {
	return []string{domainEngine.Performance, domainEngine.Setting}
}

// State implements domainService.Service.
func (s *PerformanceService) State() domainEngine.EngineState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state
}

// Init implements domainService.Service: it resolves the performance engine.
func (s *PerformanceService) Init(sCtx domainService.ServiceContext) error {
	if sCtx.AppCtx != nil {
		interError.RegisterAll(sCtx.AppCtx.ErrorContext, servicePerformance.Errors...)
	}

	key := domainEngine.Performance
	engine, found := sCtx.Engines[key]
	if !found {
		s.state = domainEngine.EngineError
		return interError.Retrieve(servicePerformance.ErrKeyEngineMissing).
			Wrap(fmt.Errorf("engine %q is not ready", key))
	}
	instance, ok := cast.As[enginePerformance.Client](engine)
	if !ok {
		s.state = domainEngine.EngineError
		return interError.Retrieve(servicePerformance.ErrKeyEngineMissing).
			Wrap(fmt.Errorf("engine %q is not a performance engine", key))
	}

	settingKey := domainEngine.EngineDep(domainEngine.GroupSetting, domainEngine.NameSetting)
	settingEngine, found := sCtx.Engines[settingKey]
	if !found {
		return interError.Retrieve(servicePerformance.ErrKeySettingMissing).
			Wrap(fmt.Errorf("engine %q is not ready", settingKey))
	}
	settings, ok := cast.As[engineSetting.Client](settingEngine)
	if !ok {
		return interError.Retrieve(servicePerformance.ErrKeySettingMissing).
			Wrap(fmt.Errorf("engine %q is not a settings engine", settingKey))
	}

	s.mu.Lock()
	s.engine = instance
	s.resolve = settings.Resolve
	s.state = domainEngine.EngineReady
	s.mu.Unlock()

	slog.Default().Warn("performance service ready", "group", "performance", "groups", len(instance.Groups()), "refresh", s.refreshInterval())
	return nil
}

// Start implements domainService.Service.
func (s *PerformanceService) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state = domainEngine.EngineRunning
	return nil
}

// Stop implements domainService.Service.
func (s *PerformanceService) Stop() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state = domainEngine.EngineStopped
	return nil
}

// Deinit implements domainService.Service.
func (s *PerformanceService) Deinit() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.engine = nil
	s.state = domainEngine.EngineStopped
	return nil
}

// Groups implements servicePerformance.Client.
//
// Groups the engine has no collector for are dropped: the interface would otherwise offer a view that always answers
// with an empty list, which reads as a broken panel rather than an unconfigured one.
func (s *PerformanceService) Groups() (servicePerformance.PerformanceGroupsDto, error) {
	engine, err := s.client()
	if err != nil {
		return servicePerformance.PerformanceGroupsDto{Groups: []servicePerformance.Group{}}, err
	}

	groups := make([]servicePerformance.Group, 0, len(engine.Groups()))
	for _, group := range engine.Groups() {
		if servicePerformance.Group(group).Known() {
			groups = append(groups, servicePerformance.Group(group))
		}
	}
	return servicePerformance.PerformanceGroupsDto{Groups: groups}, nil
}

// Snapshot implements servicePerformance.Client.
func (s *PerformanceService) Snapshot(input servicePerformance.PerformanceSnapshotInputDto) (servicePerformance.PerformanceSnapshotDto, error) {
	empty := servicePerformance.PerformanceSnapshotDto{Group: input.Group, Items: []servicePerformance.MetricDto{}}

	collector, err := s.collector(input.Group)
	if err != nil {
		return empty, err
	}

	samples, err := collector.Collect()
	if err != nil {
		return empty, err
	}
	return servicePerformance.PerformanceSnapshotDto{
		Group:    input.Group,
		Interval: s.refreshInterval().Milliseconds(),
		Items:    shapeMetrics(samples),
	}, nil
}

// History implements servicePerformance.Client.
//
// A group whose window is still empty answers with no turns rather than an error: the collector has nothing to say until
// its first tick, and that is an answer.
func (s *PerformanceService) History(input servicePerformance.PerformanceSnapshotInputDto) (servicePerformance.PerformanceHistoryDto, error) {
	empty := servicePerformance.PerformanceHistoryDto{Group: input.Group, Turns: [][]servicePerformance.MetricDto{}}

	collector, err := s.collector(input.Group)
	if err != nil {
		return empty, err
	}

	turns, err := collector.History()
	if err != nil {
		return empty, err
	}

	shaped := make([][]servicePerformance.MetricDto, 0, len(turns))
	for _, turn := range turns {
		shaped = append(shaped, shapeMetrics(turn))
	}
	return servicePerformance.PerformanceHistoryDto{
		Group:    input.Group,
		Interval: s.refreshInterval().Milliseconds(),
		Turns:    shaped,
	}, nil
}

// collector resolves the producer for one group.
//
// A group with no collector and a group this build cannot name both answer the same way: the caller asked for something
// that is not configured, and the interface shows its empty state for either.
func (s *PerformanceService) collector(group servicePerformance.Group) (enginePerformance.Collector, error) {
	engine, err := s.client()
	if err != nil {
		return nil, err
	}
	if !group.Known() {
		return nil, interError.Retrieve(servicePerformance.ErrKeyUnknownGroup).
			Wrap(fmt.Errorf("read %q: not a group", group))
	}

	collector, found := engine.Collector(enginePerformance.Group(group))
	if !found {
		return nil, interError.Retrieve(servicePerformance.ErrKeyUnknownGroup).
			Wrap(fmt.Errorf("read %q: no collector", group))
	}
	return collector, nil
}

// refreshInterval reads how often the interface should re-read a group.
//
// It is the panel's pace, not the collector's: the collectors sample on their own schedule, and this only decides how
// often the interface takes the discrete view they already hold.
func (s *PerformanceService) refreshInterval() time.Duration {
	s.mu.RLock()
	resolve := s.resolve
	s.mu.RUnlock()
	if resolve == nil {
		return defaultRefresh
	}

	raw, found := resolve(refreshKey)
	if !found {
		return defaultRefresh
	}
	entry, ok := cast.As[engineSetting.Entry[any]](raw)
	if !ok {
		return defaultRefresh
	}
	text, ok := entry.Value.(string)
	if !ok {
		return defaultRefresh
	}

	parsed, err := config.ParseDuration(text)
	if err != nil || parsed <= 0 {
		return defaultRefresh
	}
	return parsed
}

// client returns the engine, or the error a read should answer with.
func (s *PerformanceService) client() (enginePerformance.Client, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.engine == nil {
		return nil, interError.Retrieve(servicePerformance.ErrKeyEngineMissing)
	}
	return s.engine, nil
}
