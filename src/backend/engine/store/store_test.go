package engineStoreImpl

import (
	"context"
	"embed"
	"errors"
	"os"
	"path/filepath"
	"testing"

	domainContext "github.com/wensboy/lightpc/backend/domain/context"
	domainEngine "github.com/wensboy/lightpc/backend/domain/engine"
	engineStore "github.com/wensboy/lightpc/backend/domain/engine/store"
	"github.com/wensboy/lightpc/backend/internal/config"
	interError "github.com/wensboy/lightpc/backend/internal/error"
)

func newEngineContext() domainEngine.EngineContext {
	return domainEngine.EngineContext{AppCtx: &domainContext.AppContext{
		Context:      context.Background(),
		ErrorContext: domainContext.ErrorContext{interError.ErrCodeNotExist: "Not Exist"},
	}}
}

func TestFSInitRegistersStoreErrors(t *testing.T) {
	fsStore := NewFS(WithRoot(t.TempDir()))

	if err := fsStore.Init(newEngineContext()); err != nil {
		t.Fatal(err)
	}
	if err := fsStore.Ready(); err != nil {
		t.Fatal(err)
	}

	notFound := interError.Retrieve(engineStore.ErrKeyNotFound)
	if notFound.Code != interError.ErrCodeNotExist || notFound.Kind != "Not Exist" {
		t.Fatalf("not found = %+v", notFound)
	}
	if state := fsStore.State(); state != domainEngine.EngineReady {
		t.Fatalf("state = %v", state)
	}
}

func TestFSMissingFileReusesRegisteredError(t *testing.T) {
	fsStore := NewFS(WithRoot(t.TempDir()))
	if err := fsStore.Init(newEngineContext()); err != nil {
		t.Fatal(err)
	}

	if _, err := fsStore.Get(context.Background(), "missing.txt"); !errors.Is(err, interError.Retrieve(engineStore.ErrKeyNotFound)) {
		t.Fatalf("err = %v", err)
	}
}

func TestFSInitWithoutRootSettlesAsInit(t *testing.T) {
	fsStore := NewFS()

	// Preparing the root is a hook concern, so Init succeeds and settles at init; Ready is what refuses the missing
	// directory.
	if err := fsStore.Init(newEngineContext()); err != nil {
		t.Fatalf("init: %v", err)
	}
	if state := fsStore.State(); state != domainEngine.EngineInit {
		t.Fatalf("state = %v", state)
	}
	if err := fsStore.Ready(); err == nil {
		t.Fatal("ready must refuse a store without a root")
	}
	if state := fsStore.State(); state != domainEngine.EngineError {
		t.Fatalf("state after ready = %v", state)
	}
	if err := fsStore.Ready(); !errors.Is(err, interError.Retrieve(engineStore.ErrKeyInvalid)) {
		t.Fatalf("ready err = %v", err)
	}
}

func TestSQLInitWithoutPoolReportsInvalid(t *testing.T) {
	sqlStore := NewSQL()

	if err := sqlStore.Init(newEngineContext()); err != nil {
		t.Fatalf("init: %v", err)
	}
	err := sqlStore.Ready()
	if !errors.Is(err, interError.Retrieve(engineStore.ErrKeyInvalid)) {
		t.Fatalf("err = %v", err)
	}
	if state := sqlStore.State(); state != domainEngine.EngineError {
		t.Fatalf("state = %v", state)
	}
}

func newConfiguredEngineContext(t *testing.T) domainEngine.EngineContext {
	t.Helper()
	fileSource := config.NewFileSource()
	fileSource.Parse(domainContext.FsContext{Paths: []string{"../../../data/conf/default.json"}})
	return domainEngine.EngineContext{AppCtx: &domainContext.AppContext{
		Context:       context.Background(),
		ConfigContext: fileSource,
		ErrorContext:  domainContext.ErrorContext{interError.ErrCodeNotExist: "Not Exist"},
	}}
}

func TestFSInitKeepsWhatTheCallerPassed(t *testing.T) {
	// The engine does not read the document: a mode arrives through an option, so what the caller set is what Init
	// leaves in place.
	fsStore := NewFS(WithRoot(t.TempDir()), WithFileMode(0o644), WithDirMode(0o755))

	if err := fsStore.Init(newConfiguredEngineContext(t)); err != nil {
		t.Fatal(err)
	}
	if fsStore.fileMode != 0o644 || fsStore.dirMode != 0o755 {
		t.Fatalf("modes = %v/%v", fsStore.fileMode, fsStore.dirMode)
	}
}

func TestFSInitKeepsConfiguredOverrides(t *testing.T) {
	fsStore := NewFS(WithRoot(t.TempDir()), WithFileMode(0o600), WithDirMode(0o700))

	if err := fsStore.Init(newConfiguredEngineContext(t)); err != nil {
		t.Fatal(err)
	}
	if fsStore.fileMode != 0o600 || fsStore.dirMode != 0o700 {
		t.Fatalf("modes = %v/%v", fsStore.fileMode, fsStore.dirMode)
	}
}

var testEmbed embed.FS

func newEmbeddedEngineContext(t *testing.T) domainEngine.EngineContext {
	t.Helper()
	return domainEngine.EngineContext{AppCtx: &domainContext.AppContext{
		Context:      context.Background(),
		EmbedContext: domainContext.EmbedContext{"/testdata": &testEmbed},
	}}
}

func TestFSReportsMissingEmbeddedContent(t *testing.T) {
	fsStore := NewFS(WithRoot(t.TempDir()))
	if err := fsStore.Init(newEmbeddedEngineContext(t)); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	missing := interError.Retrieve(engineStore.ErrKeyNotFound)

	if _, err := fsStore.Get(ctx, "embed://testdata/hello.txt"); !errors.Is(err, missing) {
		t.Fatalf("get err = %v", err)
	}
	if _, err := fsStore.Stat(ctx, "embed://testdata"); !errors.Is(err, missing) {
		t.Fatalf("stat err = %v", err)
	}
}

func TestFSRejectsEmbeddedWrites(t *testing.T) {
	fsStore := NewFS(WithRoot(t.TempDir()))
	if err := fsStore.Init(newEmbeddedEngineContext(t)); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	readOnly := interError.Retrieve(engineStore.ErrKeyReadOnly)

	if err := fsStore.Put(ctx, "embed://testdata/hello.txt", []byte("x")); !errors.Is(err, readOnly) {
		t.Fatalf("put err = %v", err)
	}
	if err := fsStore.Delete(ctx, "embed://testdata/hello.txt"); !errors.Is(err, readOnly) {
		t.Fatalf("delete err = %v", err)
	}
	if err := fsStore.MkdirAll(ctx, "embed://testdata/sub"); !errors.Is(err, readOnly) {
		t.Fatalf("mkdir err = %v", err)
	}
}

func TestFSHookContextReportsThePreparedState(t *testing.T) {
	root := filepath.Join(t.TempDir(), "nested", "store")
	fsStore := NewFS(WithRoot(root), WithFileMode(0o644), WithDirMode(0o755))

	if err := fsStore.Init(newConfiguredEngineContext(t)); err != nil {
		t.Fatal(err)
	}
	ctx := fsStore.HookContext()
	if ctx.Root != root {
		t.Fatalf("root = %q", ctx.Root)
	}
	if ctx.DirMode != 0o755 || ctx.FileMode != 0o644 {
		t.Fatalf("modes = %v/%v", ctx.DirMode, ctx.FileMode)
	}

	// Creating the directory and validating it is what the hook does with this context.
	if err := os.MkdirAll(ctx.Root, ctx.DirMode); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := fsStore.Ready(); err != nil {
		t.Fatalf("validate: %v", err)
	}
}

func TestFSStopClosesTheStore(t *testing.T) {
	fsStore := NewFS(WithRoot(t.TempDir()))
	if err := fsStore.Init(domainEngine.EngineContext{}); err != nil {
		t.Fatal(err)
	}
	if err := fsStore.Ready(); err != nil {
		t.Fatal(err)
	}
	if err := fsStore.Start(); err != nil {
		t.Fatal(err)
	}

	// Stopping is what the runtime does, by calling the method rather than by publishing an event - the stop event is
	// announced afterwards, so a listener would only ever arrive once the store is already closed.
	if err := fsStore.Stop(); err != nil {
		t.Fatal(err)
	}

	if state := fsStore.State(); state != domainEngine.EngineStopped {
		t.Fatalf("state = %v", state)
	}
}

func TestFSRestartRetainsContext(t *testing.T) {
	fsStore := NewFS(WithRoot(t.TempDir()))
	if err := fsStore.Init(newEngineContext()); err != nil {
		t.Fatal(err)
	}
	if err := fsStore.Stop(); err != nil {
		t.Fatal(err)
	}

	if err := fsStore.Restart(); err != nil {
		t.Fatal(err)
	}
	if state := fsStore.State(); state != domainEngine.EngineReady {
		t.Fatalf("state = %v", state)
	}
}
