package serviceLogImpl

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jmoiron/sqlx"

	domainConfig "github.com/wensboy/lightpc/backend/domain/config"
	domainContext "github.com/wensboy/lightpc/backend/domain/context"
	domainEngine "github.com/wensboy/lightpc/backend/domain/engine"
	domainService "github.com/wensboy/lightpc/backend/domain/service"
	serviceLog "github.com/wensboy/lightpc/backend/domain/service/log"
	"github.com/wensboy/lightpc/backend/internal/cast"
	"github.com/wensboy/lightpc/backend/internal/config"
	interError "github.com/wensboy/lightpc/backend/internal/error"
	interLog "github.com/wensboy/lightpc/backend/internal/log"
)

var (
	_ domainService.Service = (*LogService)(nil)
	_ serviceLog.LogClient  = (*LogService)(nil)
)

// LogService serves the console log view: it reads the records of one source from that source's boundary onwards,
// runs them through the filter pipeline, and hands the result over.
//
// The service owns three things the interface never sees: the boundary of each source, the filters, and the reader
// that turns a boundary into rows. None of them is exposed, so the interface only sends the source it picked and the
// parameters its toolbar holds.
type LogService struct {
	mu sync.RWMutex
	// stores hold the database each listener reads from, keyed by listener name.
	stores map[string]*sqlx.DB
	// boundaries hold the instant each source is read from, keyed by name. A source appears here the first time it
	// is asked about, so the table stays the registry and nothing has to be declared twice.
	boundaries map[string]int64
	// names are the listeners the document declares, in declaration order.
	names []string
	// chain runs the steps in order; each one narrows what the previous kept.
	chain *interLog.FilterChain[serviceLog.LogRecordDto]
	// steps are the filters the toolbar can retune, kept apart from the chain so a parameter change does not rebuild it.
	levels  *levelFilter
	pattern *patternFilter
	group   *groupFilter
	// offsets convert a source specific instant onto the millisecond clock the table stores.
	now   func() int64
	limit int

	state domainEngine.EngineState
}

// NewLogService builds the service. Init resolves the database and registers the sources.
func NewLogService() *LogService {
	return &LogService{
		boundaries: map[string]int64{},
		stores:     map[string]*sqlx.DB{},
		state:      domainEngine.EnginePending,
		now:        func() int64 { return time.Now().UnixMilli() },
	}
}

// Group implements domainService.Service.
func (s *LogService) Group() string { return domainService.GroupLog }

// Deps implements domainService.Service.
func (s *LogService) Deps() []string { return []string{domainEngine.StoreDb} }

// State implements domainService.Service.
func (s *LogService) State() domainEngine.EngineState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state
}

// Init implements domainService.Service.
//
// The boundary of every source starts at the moment the service comes up. Nothing is read from before that instant,
// which is what makes a restart show only the logs of the current process while the table keeps the full history.
func (s *LogService) Init(sCtx domainService.ServiceContext) error {
	if sCtx.AppCtx != nil {
		interError.RegisterAll(sCtx.AppCtx.ErrorContext, serviceLog.Errors...)
	}
	if sCtx.AppCtx == nil || sCtx.AppCtx.ConfigContext == nil {
		return interError.Retrieve(serviceLog.ErrKeyDatabaseMissing).
			Wrap(fmt.Errorf("no configuration is reachable"))
	}

	settings := domainContext.Decode[serviceLog.Config](sCtx.AppCtx.ConfigContext, configKey)
	if settings.Limit <= 0 {
		return interError.Retrieve(serviceLog.ErrKeyDatabaseMissing).
			Wrap(fmt.Errorf("limit is not configured"))
	}
	if len(settings.Listeners) == 0 {
		return interError.Retrieve(serviceLog.ErrKeyListenerUnknown).
			Wrap(fmt.Errorf("no listener is declared"))
	}

	engineKey := domainEngine.EngineDep(domainEngine.GroupStore, domainEngine.NameDb)
	engine, found := sCtx.Engines[engineKey]
	if !found {
		return interError.Retrieve(serviceLog.ErrKeyDatabaseMissing).
			Wrap(fmt.Errorf("engine %q is not ready", engineKey))
	}

	// Every listener names a database instance through a ref resource, and the store answers it: the service never reads
	// a connection string of its own.
	names := make([]string, 0, len(settings.Listeners))
	stores := make(map[string]*sqlx.DB, len(settings.Listeners))
	for _, listener := range settings.Listeners {
		resource, err := config.NewResource(listener.Source.Path)
		if err != nil {
			return interError.Retrieve(serviceLog.ErrKeyDatabaseMissing).
				Wrap(fmt.Errorf("listener %q: %w", listener.Name, err))
		}
		key, err := resource.ResourceRef()
		if err != nil {
			return interError.Retrieve(serviceLog.ErrKeyDatabaseMissing).
				Wrap(fmt.Errorf("listener %q: %w", listener.Name, err))
		}
		answer, ok := engine.Resource(key)
		if !ok {
			return interError.Retrieve(serviceLog.ErrKeyDatabaseMissing).
				Wrap(fmt.Errorf("listener %q: database %q is not registered", listener.Name, key))
		}
		pool, ok := cast.As[*sqlx.DB](answer)
		if !ok {
			return interError.Retrieve(serviceLog.ErrKeyDatabaseMissing).
				Wrap(fmt.Errorf("listener %q: %q is not a database pool", listener.Name, key))
		}
		names = append(names, listener.Name)
		stores[listener.Name] = pool
	}

	chain, levels, pattern, group, err := buildFilters(settings.Filters)
	if err != nil {
		return err
	}

	start := s.now()
	if sCtx.AppCtx != nil && sCtx.AppCtx.ConfigContext != nil {
		if value, found := sCtx.AppCtx.ConfigContext.Lookup(domainConfig.ExtraProcStartTime); found {
			if instant, ok := cast.To[int64](value); ok && instant > 0 {
				start = instant
			}
		}
	}

	s.mu.Lock()
	s.stores = stores
	s.names = names
	s.limit = settings.Limit
	s.chain = chain
	s.levels = levels
	s.pattern = pattern
	s.group = group
	s.boundaries = map[string]int64{}
	for _, name := range names {
		s.boundaries[name] = start
	}
	s.mu.Unlock()

	s.state = domainEngine.EngineReady
	slog.Default().Warn("log service ready", "group", "log", "listeners", len(names), "limit", settings.Limit, "filters", len(settings.Filters))
	return nil
}

// Start implements domainService.Service.
func (s *LogService) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state = domainEngine.EngineRunning
	return nil
}

// Stop implements domainService.Service.
func (s *LogService) Stop() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state = domainEngine.EngineStopped
	return nil
}

// Deinit implements domainService.Service.
func (s *LogService) Deinit() error { return s.Stop() }

// Listeners implements serviceLog.LogClient.
//
// The answer is the declared list rather than a query: a listener is configured, so it exists whether or not it has
// written anything yet, and the picker should not gain an entry only once a record arrives.
func (s *LogService) Listeners() ([]serviceLog.ListenerDto, error) {
	s.mu.RLock()
	names := append([]string(nil), s.names...)
	s.mu.RUnlock()

	entries := make([]serviceLog.ListenerDto, 0, len(names))
	for _, name := range names {
		entries = append(entries, serviceLog.ListenerDto{Name: name, Title: name})
	}
	return entries, nil
}

// Groups implements serviceLog.LogClient.
//
// A group lives inside detail, so the list is learned from the records themselves: the newest batch is enough, because a
// group that stopped being written still has its records in the range the batch covers.
func (s *LogService) Groups(listener string) ([]serviceLog.GroupDto, error) {
	s.mu.RLock()
	store := s.stores[listener]
	limit := s.limit
	s.mu.RUnlock()

	if store == nil {
		return nil, interError.Retrieve(serviceLog.ErrKeyListenerUnknown).
			Wrap(fmt.Errorf("listener %q is not declared", listener))
	}

	records, err := s.latest(context.Background(), store, s.boundaryOf(listener), limit)
	if err != nil {
		return nil, err
	}

	names := groupsIn(records)
	entries := make([]serviceLog.GroupDto, 0, len(names))
	for _, name := range names {
		entries = append(entries, serviceLog.GroupDto{Name: name})
	}
	return entries, nil
}

// Records implements serviceLog.LogClient.
//
// The order is: read from the listener, then run the pipeline. Reading first keeps the filters free of any knowledge
// about where the records came from, and it lets a filtered read still be a single capped query.
func (s *LogService) Records(query serviceLog.LogQueryDto) (serviceLog.LogRecordsDto, error) {
	s.mu.RLock()
	store := s.stores[query.Listener]
	limit := s.limit
	chain := s.chain
	s.mu.RUnlock()

	if store == nil {
		return serviceLog.LogRecordsDto{}, interError.Retrieve(serviceLog.ErrKeyListenerUnknown).
			Wrap(fmt.Errorf("listener %q is not declared", query.Listener))
	}
	if query.Limit > 0 {
		limit = query.Limit
	}

	boundary := s.boundaryOf(query.Listener)
	records, err := s.latest(context.Background(), store, boundary, limit)
	if err != nil {
		return serviceLog.LogRecordsDto{}, err
	}

	// Each step returns the slice it was given when it lets everything through, so an untouched filter costs one
	// nil check rather than a copy.
	if chain != nil {
		narrowed, err := chain.Retrieve(records)
		if err != nil {
			return serviceLog.LogRecordsDto{}, err
		}
		records = narrowed
	}

	if records == nil {
		records = []serviceLog.LogRecordDto{}
	}
	return serviceLog.LogRecordsDto{Records: records, Boundary: boundary}, nil
}

// Clear implements serviceLog.LogClient.
//
// Only the boundary of the named source moves. The rows stay in the table, so a reader asking for a wider range still
// finds them; what changes is where the console starts looking.
func (s *LogService) Clear(listener string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if listener == "" {
		return interError.Retrieve(serviceLog.ErrKeyListenerUnknown)
	}
	s.boundaries[listener] = s.now()
	return nil
}

// SetFilter implements serviceLog.LogClient.
//
// The payload is handed to every filter as is: each one reads the part it owns and ignores the rest, which is what
// keeps one filter invisible to the others. A filter that changes nothing is still called, so a parameter reset
// takes effect on the next read without a second entry point.
func (s *LogService) SetFilter(params serviceLog.FilterParamsDto) error {
	s.mu.RLock()
	levels, pattern, group := s.levels, s.pattern, s.group
	s.mu.RUnlock()

	if levels != nil {
		levels.Set(params.Levels)
	}
	if pattern != nil {
		pattern.Set(params.Pattern)
	}
	// The group has its own field rather than sharing the pattern one: the two are different questions, and a payload
	// that carried both through one string would make the toolbar decide which it was sending.
	if group != nil && params.Group != "" {
		group.Set(params.Group)
	}
	return nil
}
