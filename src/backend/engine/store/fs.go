package engineStoreImpl

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	domainEngine "github.com/wensboy/lightpc/backend/domain/engine"
	engineStore "github.com/wensboy/lightpc/backend/domain/engine/store"
	"github.com/wensboy/lightpc/backend/internal/config"
	interError "github.com/wensboy/lightpc/backend/internal/error"
)

var (
	_ engineStore.FsClient = (*FS)(nil)
	_ domainEngine.Engine  = (*FS)(nil)
)

// FSOption is a critical construction parameter for FS.
type FSOption func(*FS)

// WithRoot sets the root directory of FS.
func WithRoot(root string) FSOption {
	return func(f *FS) { f.root = root }
}

// WithFileMode sets the mode applied to the files FS creates.
func WithFileMode(mode fs.FileMode) FSOption {
	return func(f *FS) {
		if mode != 0 {
			f.fileMode = mode
		}
	}
}

// WithDirMode sets the mode applied to the directories FS creates.
func WithDirMode(mode fs.FileMode) FSOption {
	return func(f *FS) {
		if mode != 0 {
			f.dirMode = mode
		}
	}
}

// Chroot is one directory the store may serve, and the name is how it is addressed.
type Chroot struct {
	Name     string
	Path     string
	FileMode fs.FileMode
	DirMode  fs.FileMode
}

// FS implements engineStore.FsClient and confines every operation below the active root.
//
// It holds every chroot the document declares and serves one at a time: switching is what makes a path resolve against
// a different directory without a second engine, and the operations themselves never learn that a switch happened.
type FS struct {
	chroots  map[string]Chroot
	root     string
	fileMode fs.FileMode
	dirMode  fs.FileMode

	mu     sync.RWMutex
	ectx   domainEngine.EngineContext
	state  domainEngine.EngineState
	closed bool
}

// WithChroots sets every directory the store may serve, keyed by the name the document gave it.
func WithChroots(chroots map[string]Chroot) FSOption {
	return func(f *FS) {
		f.chroots = chroots
	}
}

// NewFS builds an FS. Every field starts at its zero value; defaults come from configuration during Init.
func NewFS(opts ...FSOption) *FS {
	f := &FS{state: domainEngine.EnginePending}
	for _, opt := range opts {
		opt(f)
	}
	return f
}

// Group implements domainEngine.Engine.
// Chroot switches the active root to the named chroot, and reports whether the name exists.
//
// The switch is global to the engine rather than per call: a reader asks once, then uses the same client for a series of
// operations, and having each of them name the chroot again would repeat the lookup on every path.
func (f *FS) Chroot(name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	chroot, found := f.chroots[name]
	if !found {
		return interError.Retrieve(engineStore.ErrKeyNotFound).Wrap(fmt.Errorf("chroot %q is not declared", name))
	}
	f.root = chroot.Path
	f.fileMode = chroot.FileMode
	f.dirMode = chroot.DirMode
	return nil
}

// Resource implements domainEngine.Engine: the named chroot as a client of its own.
//
// The answer is a view rather than the engine itself, so the caller can hold two directories at once without one of them
// moving when the other switches.
func (f *FS) Resource(key string) (any, bool) {
	f.mu.RLock()
	chroot, found := f.chroots[key]
	f.mu.RUnlock()
	if !found {
		return nil, false
	}

	view := NewFS(WithRoot(chroot.Path), WithFileMode(chroot.FileMode), WithDirMode(chroot.DirMode))
	return view, true
}

func (f *FS) Group() string { return domainEngine.GroupStore }

// Name implements domainEngine.Engine.
func (f *FS) Name() string { return domainEngine.NameFs }

// Deps implements domainEngine.Engine.
func (f *FS) Deps() []string { return []string{} }

// State implements domainEngine.Engine.
func (f *FS) State() domainEngine.EngineState {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.state
}

// Init implements domainEngine.Engine: it keeps the engine context, publishes the store errors,
// applies configuration defaults for fields left at their zero value, ensures root and watches signals.
func (f *FS) Init(eCtx domainEngine.EngineContext) error {
	f.setState(domainEngine.EnginePending)
	if eCtx.AppCtx != nil {
		interError.RegisterAll(eCtx.AppCtx.ErrorContext, engineStore.Errors...)
	}

	f.mu.Lock()
	f.ectx = eCtx
	f.mu.Unlock()

	f.setState(domainEngine.EngineInit)
	return nil
}

// Ready implements domainEngine.Engine: it reports whether the root the engine was given can actually be served.
//
// The check is separate from Init because the two answer different questions: Init takes what it is handed, Ready decides
// whether what it took is usable. A hook may prepare the directory between them, and that preparation must not be part of
// what Init promises.
func (f *FS) Ready() error {
	f.mu.Lock()
	if f.root == "" {
		f.mu.Unlock()
		f.setState(domainEngine.EngineError)
		return interError.Retrieve(engineStore.ErrKeyInvalid).Wrap(errors.New("root not configured"))
	}
	// Resolving is not a check, it is part of taking the root: a path through a symlink would otherwise be compared
	// against unresolved ones later.
	if real, err := filepath.EvalSymlinks(f.root); err == nil {
		f.root = real
	}
	f.mu.Unlock()

	f.setState(domainEngine.EngineReady)
	return nil
}

// Start implements domainEngine.Engine. FS serves requests synchronously, so it only moves the state.
func (f *FS) Start() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.state != domainEngine.EngineReady {
		return interError.Retrieve(engineStore.ErrKeyNotReady).
			Wrap(fmt.Errorf("fs is %s", f.state))
	}
	f.state = domainEngine.EngineRunning
	return nil
}

// Restart implements domainEngine.Engine by reopening root with the retained context and validating it again.
func (f *FS) Restart() error {
	f.mu.Lock()
	f.closed = false
	eCtx := f.ectx
	f.mu.Unlock()
	if err := f.Init(eCtx); err != nil {
		return err
	}
	return f.Ready()
}

// Stop implements domainEngine.Engine by closing the engineStore.
func (f *FS) Stop() error { return f.Close() }

// HookContext implements the store hook contract: it reports what a hook needs before the store starts.
func (f *FS) HookContext() engineStore.FsHookContext {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return engineStore.FsHookContext{
		Root:          f.root,
		FileMode:      f.fileMode,
		DirMode:       f.dirMode,
		EngineContext: f.ectx,
	}
}

// Get implements engineStore.FsClient.Get.
func (f *FS) Get(ctx context.Context, p string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if fsys, inner, ok := f.embedTarget(p); ok {
		data, err := fsys.ReadFile(inner)
		if err != nil {
			return nil, mapEmbedErr(err)
		}
		return data, nil
	}
	root, _, _, err := f.rootAndModes()
	if err != nil {
		return nil, err
	}
	abs, err := resolve(root, p)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return nil, mapFSErr(err)
	}
	return data, nil
}

// Put implements engineStore.FsClient.Put.
func (f *FS) Put(ctx context.Context, p string, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, _, ok := f.embedTarget(p); ok {
		return interError.Retrieve(engineStore.ErrKeyReadOnly)
	}
	root, fileMode, _, err := f.rootAndModes()
	if err != nil {
		return err
	}
	abs, err := resolve(root, p)
	if err != nil {
		return err
	}
	return mapFSErr(os.WriteFile(abs, data, fileMode))
}

// Delete implements engineStore.FsClient.Delete.
func (f *FS) Delete(ctx context.Context, p string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, _, ok := f.embedTarget(p); ok {
		return interError.Retrieve(engineStore.ErrKeyReadOnly)
	}
	root, _, _, err := f.rootAndModes()
	if err != nil {
		return err
	}
	abs, err := resolve(root, p)
	if err != nil {
		return err
	}
	return mapFSErr(os.Remove(abs))
}

// Stat implements engineStore.FsClient.Stat.
func (f *FS) Stat(ctx context.Context, p string) (engineStore.FileInfo, error) {
	if err := ctx.Err(); err != nil {
		return engineStore.FileInfo{}, err
	}
	if fsys, inner, ok := f.embedTarget(p); ok {
		info, err := fs.Stat(fsys, inner)
		if err != nil {
			return engineStore.FileInfo{}, mapEmbedErr(err)
		}
		return engineStore.FileInfo{
			Path:    inner,
			Size:    info.Size(),
			Mode:    info.Mode(),
			ModTime: info.ModTime(),
			IsDir:   info.IsDir(),
		}, nil
	}
	root, _, _, err := f.rootAndModes()
	if err != nil {
		return engineStore.FileInfo{}, err
	}
	abs, err := resolve(root, p)
	if err != nil {
		return engineStore.FileInfo{}, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return engineStore.FileInfo{}, mapFSErr(err)
	}
	rel, _ := filepath.Rel(root, abs)
	return engineStore.FileInfo{
		Path:    rel,
		Size:    info.Size(),
		Mode:    info.Mode(),
		ModTime: info.ModTime(),
		IsDir:   info.IsDir(),
	}, nil
}

// List implements engineStore.FsClient.List.
func (f *FS) List(ctx context.Context, prefix string) ([]engineStore.FileInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if fsys, inner, ok := f.embedTarget(prefix); ok {
		var out []engineStore.FileInfo
		walkErr := fs.WalkDir(fsys, inner, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			out = append(out, engineStore.FileInfo{
				Path:    p,
				Size:    info.Size(),
				Mode:    info.Mode(),
				ModTime: info.ModTime(),
				IsDir:   info.IsDir(),
			})
			return nil
		})
		if walkErr != nil {
			return nil, mapEmbedErr(walkErr)
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
		return out, nil
	}
	root, _, _, err := f.rootAndModes()
	if err != nil {
		return nil, err
	}
	base, err := resolve(root, prefix)
	if err != nil {
		return nil, err
	}

	var out []engineStore.FileInfo
	walkErr := filepath.WalkDir(base, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		out = append(out, engineStore.FileInfo{
			Path:    rel,
			Size:    info.Size(),
			Mode:    info.Mode(),
			ModTime: info.ModTime(),
			IsDir:   info.IsDir(),
		})
		return nil
	})
	if walkErr != nil {
		return nil, mapFSErr(walkErr)
	}

	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// MkdirAll implements engineStore.FsClient.MkdirAll.
func (f *FS) MkdirAll(ctx context.Context, p string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, _, ok := f.embedTarget(p); ok {
		return interError.Retrieve(engineStore.ErrKeyReadOnly)
	}
	root, _, dirMode, err := f.rootAndModes()
	if err != nil {
		return err
	}
	abs, err := resolve(root, p)
	if err != nil {
		return err
	}
	return mapFSErr(os.MkdirAll(abs, dirMode))
}

// Close implements engineStore.FsClient.Close and is idempotent.
func (f *FS) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	f.state = domainEngine.EngineStopped
	return nil
}

// rootAndModes snapshots root and both modes, and reports an error when FS is invalid or closed.
func (f *FS) rootAndModes() (string, fs.FileMode, fs.FileMode, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.closed {
		return "", 0, 0, interError.Retrieve(engineStore.ErrKeyClosed)
	}
	if f.root == "" {
		return "", 0, 0, interError.Retrieve(engineStore.ErrKeyInvalid).Wrap(errors.New("FS not validated, call Validate first"))
	}
	return f.root, f.fileMode, f.dirMode, nil
}

// embedTarget resolves p to an embedded file system and the path inside it. The longest matching
// EmbedContext key wins, so "/frontend/dist" is preferred over "/frontend". Reads use the returned
// pair, writes must be rejected because embedded content is immutable.
func (f *FS) embedTarget(p string) (*embed.FS, string, bool) {
	resource, err := config.NewResource(p)
	if err != nil || !resource.IsEmbed() {
		return nil, "", false
	}
	inside, err := resource.FsPath()
	if err != nil {
		return nil, "", false
	}

	f.mu.RLock()
	appCtx := f.ectx.AppCtx
	f.mu.RUnlock()
	if appCtx == nil {
		return nil, "", false
	}

	rest := inside
	var (
		found   *embed.FS
		inner   string
		matched int
	)
	for key, fsys := range appCtx.EmbedContext {
		if fsys == nil {
			continue
		}
		// The context key selects the file system while the whole remaining path stays intact: an
		// embed directive such as "all:data" keeps "data/" as the first segment inside the FS.
		prefix := strings.Trim(key, "/")
		if rest != prefix && !strings.HasPrefix(rest, prefix+"/") {
			continue
		}
		if len(prefix) > matched {
			found, inner, matched = fsys, rest, len(prefix)
		}
	}
	return found, inner, found != nil
}

// mapEmbedErr translates io/fs errors into store errors so callers can use errors.Is.
func mapEmbedErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return interError.Retrieve(engineStore.ErrKeyNotFound).Wrap(err)
	}
	return err
}

// resolve maps the virtual path p to an absolute path below root. A p that carries an explicit proto
// is anchored at root first, so configured local:// values and plain store paths share one entry point.
func resolve(root, p string) (string, error) {
	resource, err := config.NewResource(p)
	if err != nil {
		return "", interError.Retrieve(engineStore.ErrKeyInvalid).Wrap(err)
	}
	if resource.IsEmbed() {
		return "", interError.Retrieve(engineStore.ErrKeyInvalid)
	}

	rel := p
	if resource.HasScheme() {
		var ok bool
		rel, ok = resource.Relative(root)
		if !ok {
			return "", interError.Retrieve(engineStore.ErrKeyEscape)
		}
	}

	clean := filepath.Clean("/" + rel)
	rel = strings.TrimPrefix(clean, string(filepath.Separator))
	abs := filepath.Join(root, rel)

	if !withinRoot(root, abs) {
		return "", interError.Retrieve(engineStore.ErrKeyEscape)
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		if !withinRoot(root, real) {
			return "", interError.Retrieve(engineStore.ErrKeyEscape)
		}
		return real, nil
	}
	return abs, nil
}

// withinRoot reports whether target stays below root. Both paths must be absolute.
func withinRoot(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// mapFSErr translates os level errors into store errors so callers can use errors.Is.
func mapFSErr(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, os.ErrNotExist):
		return interError.Retrieve(engineStore.ErrKeyNotFound).Wrap(err)
	case errors.Is(err, os.ErrExist):
		return interError.Retrieve(engineStore.ErrKeyExist).Wrap(err)
	default:
		return err
	}
}

// setState stores the engine state.
func (f *FS) setState(state domainEngine.EngineState) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state = state
}
