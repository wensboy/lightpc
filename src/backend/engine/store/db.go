package engineStoreImpl

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/jmoiron/sqlx"
	domainEngine "github.com/wensboy/lightpc/backend/domain/engine"
	engineStore "github.com/wensboy/lightpc/backend/domain/engine/store"
	interError "github.com/wensboy/lightpc/backend/internal/error"
)

var (
	_ engineStore.DBStore = (*SQL)(nil)
	_ domainEngine.Engine = (*SQL)(nil)
)

// SQLOption is a critical construction parameter for SQL.
type SQLOption func(*SQL)

// WithDB sets the underlying sqlx connection pool.
func WithDB(db *sqlx.DB) SQLOption {
	return func(s *SQL) { s.db = db }
}

// SQL implements engineStore.DBStore and engineStore.DbClient on top of sqlx.
//
// One engine owns several connections: a driver may hold more than one database, so they are keyed by
// "driver.name". The engine itself answers as the first registered connection, which keeps a single database
// setup unchanged while adding the lookup for the multi database case.
type SQL struct {
	db           *sqlx.DB
	queryTimeout time.Duration

	pools   map[string]*sqlx.DB
	drivers map[string]engineStore.Driver

	mu     sync.RWMutex
	ectx   domainEngine.EngineContext
	state  domainEngine.EngineState
	closed bool
}

// sqlTx adapts *sqlx.Tx to engineStore.Tx.
type sqlTx struct {
	tx *sqlx.Tx
}

// NewSQL builds a SQL instance. Callers must call Validate before concurrent use.
func NewSQL(opts ...SQLOption) *SQL {
	s := &SQL{
		state:   domainEngine.EnginePending,
		pools:   make(map[string]*sqlx.DB, 4),
		drivers: make(map[string]engineStore.Driver, 4),
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// WithQueryTimeout sets the timeout applied to every Dispatch and returns *SQL for chaining.
// It must be called before concurrent use.
func (s *SQL) WithQueryTimeout(d time.Duration) *SQL {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.queryTimeout = d
	return s
}

// Register adds a connection under key and reports whether it was added. The first registration wins: a
// duplicate key is ignored so a misconfiguration can never shadow a working connection.
func (s *SQL) Register(key string, driver engineStore.Driver, db *sqlx.DB) bool {
	if key == "" || db == nil {
		return false
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.pools[key]; exists {
		return false
	}
	s.pools[key] = db
	s.drivers[key] = driver
	if s.db == nil {
		// The first connection answers the single database methods.
		s.db = db
	}
	return true
}

// HasKey reports whether key is already registered. The caller checks it before opening a connection: for a
// file backed driver, opening is what creates the file, so a duplicate must be rejected earlier than Register.
func (s *SQL) HasKey(key string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, found := s.pools[key]
	return found
}

// DB implements engineStore.DbClient: it resolves a connection by its key.
func (s *SQL) DB(key string) (engineStore.DBStore, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	db, found := s.pools[key]
	if !found {
		return nil, false
	}
	return NewSQL(WithDB(db)), true
}

// RawDB returns the pool behind key.
//
// It exists for a consumer that has to speak sqlx directly, such as a log handler that inserts into its own table.
// The store contract stays the normal path: this accessor is the exception, not a second interface.
func (s *SQL) RawDB(key string) (*sqlx.DB, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	db, found := s.pools[key]
	return db, found
}

// DBKeys implements engineStore.DbClient: it lists every registered key.
func (s *SQL) DBKeys() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	keys := make([]string, 0, len(s.pools))
	for key := range s.pools {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

// DriverOf returns the driver a key was registered with.
func (s *SQL) DriverOf(key string) (engineStore.Driver, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	driver, found := s.drivers[key]
	return driver, found
}

// Group implements domainEngine.Engine.
// Resource implements domainEngine.Engine.
//
// Nothing is addressable by key yet, so every lookup misses. The method exists so a caller can ask without knowing
// which engine holds what; when one of them does hold addresses, only that implementation changes.
func (s *SQL) Resource(key string) (any, bool) {
	return nil, false
}

func (s *SQL) Group() string { return domainEngine.GroupStore }

// Name implements domainEngine.Engine.
func (s *SQL) Name() string { return domainEngine.NameDb }

// Deps implements domainEngine.Engine.
func (s *SQL) Deps() []string { return []string{} }

// State implements domainEngine.Engine.
func (s *SQL) State() domainEngine.EngineState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state
}

// Init implements domainEngine.Engine: it keeps the engine context, publishes the store errors,
// validates the pool and watches signals.
func (s *SQL) Init(eCtx domainEngine.EngineContext) error {
	s.setState(domainEngine.EnginePending)
	if eCtx.AppCtx != nil {
		interError.RegisterAll(eCtx.AppCtx.ErrorContext, engineStore.Errors...)
	}

	s.mu.Lock()
	s.ectx = eCtx
	s.mu.Unlock()

	s.setState(domainEngine.EngineInit)
	return nil
}

// Ready implements domainEngine.Engine: it reports whether a pool was handed over.
func (s *SQL) Ready() error {
	s.mu.RLock()
	configured := s.db != nil
	s.mu.RUnlock()
	if !configured {
		s.setState(domainEngine.EngineError)
		return interError.Retrieve(engineStore.ErrKeyInvalid).Wrap(errors.New("db not configured"))
	}
	s.setState(domainEngine.EngineReady)
	return nil
}

// Start implements domainEngine.Engine. SQL serves requests synchronously, so it only moves the state.
func (s *SQL) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state != domainEngine.EngineReady {
		return interError.Retrieve(engineStore.ErrKeyNotReady).
			Wrap(fmt.Errorf("sql is %s", s.state))
	}
	s.state = domainEngine.EngineRunning
	return nil
}

// Restart implements domainEngine.Engine by reopening the pool with the retained context and validating it again.
func (s *SQL) Restart() error {
	s.mu.Lock()
	s.closed = false
	eCtx := s.ectx
	s.mu.Unlock()
	if err := s.Init(eCtx); err != nil {
		return err
	}
	return s.Ready()
}

// Stop implements domainEngine.Engine by closing the engineStore.
func (s *SQL) Stop() error { return s.Close() }

// Validate checks that the connection pool is configured. It must be called before concurrent use.
// HookContext implements the database hook contract: it reports the context a hook needs before the pool is
// handed to a service.
func (s *SQL) HookContext() engineStore.DbHookContext {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return engineStore.DbHookContext{EngineContext: s.ectx}
}

// Dispatch implements engineStore.Dispatcher.
func (s *SQL) Dispatch(ctx context.Context, cmd engineStore.Command) (engineStore.Response, error) {
	db, timeout, err := s.snapshot()
	if err != nil {
		return nil, err
	}
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	switch c := cmd.(type) {
	case engineStore.QueryCommand:
		rows, err := db.QueryxContext(ctx, c.SQL, c.Args...)
		if err != nil {
			return nil, err
		}
		return engineStore.QueryResponse{Rows: rows}, nil
	case engineStore.ExecCommand:
		res, err := db.ExecContext(ctx, c.SQL, c.Args...)
		if err != nil {
			return nil, err
		}
		return engineStore.ExecResponse{Result: res}, nil
	default:
		return nil, interError.Retrieve(engineStore.ErrKeyUnsupportedCommand).Wrap(fmt.Errorf("unsupported command %T", cmd))
	}
}

// Begin implements engineStore.DBStore.Begin.
func (s *SQL) Begin(ctx context.Context) (engineStore.Tx, error) {
	db, _, err := s.snapshot()
	if err != nil {
		return nil, err
	}
	tx, err := db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, err
	}
	return &sqlTx{tx: tx}, nil
}

// Close implements engineStore.DBStore.Close and is idempotent.
func (s *SQL) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	db := s.db
	s.mu.Unlock()

	if db == nil {
		s.setState(domainEngine.EngineStopped)
		return nil
	}
	if err := db.Close(); err != nil {
		s.setState(domainEngine.EngineError)
		return err
	}
	s.setState(domainEngine.EngineStopped)
	return nil
}

// Dispatch implements engineStore.Dispatcher with the same semantics as SQL.Dispatch.
func (t *sqlTx) Dispatch(ctx context.Context, cmd engineStore.Command) (engineStore.Response, error) {
	switch c := cmd.(type) {
	case engineStore.QueryCommand:
		rows, err := t.tx.QueryxContext(ctx, c.SQL, c.Args...)
		if err != nil {
			return nil, err
		}
		return engineStore.QueryResponse{Rows: rows}, nil
	case engineStore.ExecCommand:
		res, err := t.tx.ExecContext(ctx, c.SQL, c.Args...)
		if err != nil {
			return nil, err
		}
		return engineStore.ExecResponse{Result: res}, nil
	default:
		return nil, interError.Retrieve(engineStore.ErrKeyUnsupportedCommand).Wrap(fmt.Errorf("unsupported command %T", cmd))
	}
}

// Commit implements engineStore.Tx.Commit.
func (t *sqlTx) Commit() error { return t.tx.Commit() }

// Rollback implements engineStore.Tx.Rollback.
func (t *sqlTx) Rollback() error { return t.tx.Rollback() }

// setState stores the engine state.
func (s *SQL) setState(state domainEngine.EngineState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state = state
}

// snapshot snapshots the pool and the timeout, and reports an error when SQL is invalid or closed.
func (s *SQL) snapshot() (*sqlx.DB, time.Duration, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return nil, 0, interError.Retrieve(engineStore.ErrKeyClosed)
	}
	if s.db == nil {
		return nil, 0, interError.Retrieve(engineStore.ErrKeyInvalid).Wrap(errors.New("db not configured"))
	}
	return s.db, s.queryTimeout, nil
}
