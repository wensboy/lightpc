package bootstrap

import (
	"log/slog"

	"fmt"
	"os"
	"path/filepath"

	domainContext "github.com/wensboy/lightpc/backend/domain/context"
	domainEngine "github.com/wensboy/lightpc/backend/domain/engine"
	engineLog "github.com/wensboy/lightpc/backend/domain/engine/log"
	engineNotice "github.com/wensboy/lightpc/backend/domain/engine/notice"
	enginePerformance "github.com/wensboy/lightpc/backend/domain/engine/performance"
	domainEngineSetting "github.com/wensboy/lightpc/backend/domain/engine/setting"
	domainEngineStore "github.com/wensboy/lightpc/backend/domain/engine/store"
	engineStore "github.com/wensboy/lightpc/backend/domain/engine/store"
	domainRuntime "github.com/wensboy/lightpc/backend/domain/runtime"
	engineLogImpl "github.com/wensboy/lightpc/backend/engine/log"
	engineNoticeImpl "github.com/wensboy/lightpc/backend/engine/notice"
	enginePerformanceImpl "github.com/wensboy/lightpc/backend/engine/performance"
	engineSettingImpl "github.com/wensboy/lightpc/backend/engine/setting"
	engineStoreImpl "github.com/wensboy/lightpc/backend/engine/store"
	"github.com/wensboy/lightpc/backend/internal/cast"
	"github.com/wensboy/lightpc/backend/internal/config"
	interError "github.com/wensboy/lightpc/backend/internal/error"
	"github.com/wensboy/lightpc/backend/internal/perf"
)

// SetupStore registers the file store.
//
// Preparing the root directory and checking that it is usable are bootstrap decisions, not engine phases:
// they run in the pre start hook so the engine only has to report the state it was initialised with.
func SetupStore(cfg domainContext.ConfigContext, er *domainRuntime.EngineRuntime) {
	settings := domainContext.Decode[domainEngineStore.Config](cfg, "default.runtime.engines.store")

	// Every declared chroot becomes an entry the engine can serve; the document's root names the one it starts on.
	chroots := make(map[string]engineStoreImpl.Chroot, len(settings.Fs.Chroots))
	for _, declared := range settings.Fs.Chroots {
		resource, err := config.NewResource(declared.Path)
		if err != nil {
			slog.Default().Warn("store chroot skipped", "group", "bootstrap", "name", declared.Name, "err", err)
			continue
		}
		resolved, err := resource.FsPath()
		if err != nil {
			slog.Default().Warn("store chroot skipped", "group", "bootstrap", "name", declared.Name, "err", err)
			continue
		}
		chroots[declared.Name] = engineStoreImpl.Chroot{
			Name:     declared.Name,
			Path:     resolved,
			FileMode: engineStore.ParseMode(declared.FileMode),
			DirMode:  engineStore.ParseMode(declared.DirMode),
		}
	}

	fsOptions := make([]engineStoreImpl.FSOption, 0, 5)
	if len(chroots) > 0 {
		fsOptions = append(fsOptions, engineStoreImpl.WithChroots(chroots))
	}

	// The starting root is settled here rather than in a hook: Ready runs before the start hooks, and a store without a
	// root has nothing to check.
	if starting, found := chroots[settings.Fs.Root]; found {
		fsOptions = append(fsOptions,
			engineStoreImpl.WithRoot(starting.Path),
			engineStoreImpl.WithFileMode(starting.FileMode),
			engineStoreImpl.WithDirMode(starting.DirMode),
		)
	}
	fsStore := engineStoreImpl.NewFS(fsOptions...)
	er.Register(&domainEngine.EngineHook{
		Engine: fsStore,
		PreStart: func(e domainEngine.Engine) error {
			store, ok := cast.As[*engineStoreImpl.FS](e)
			if !ok {
				return interError.Retrieve(domainEngineStore.ErrKeyInvalid).
					Wrap(fmt.Errorf("store hook: unexpected engine %T", e))
			}

			// The document names the chroot the store starts on. Switching here rather than in Init keeps the engine
			// free of the configuration, and a name that does not resolve is a setup mistake worth reporting.
			if settings.Fs.Root != "" {
				if err := store.Chroot(settings.Fs.Root); err != nil {
					return err
				}
			}

			ctx := store.HookContext()
			if ctx.Root != "" && ctx.DirMode != 0 {
				if err := os.MkdirAll(ctx.Root, ctx.DirMode); err != nil {
					return interError.Retrieve(domainEngineStore.ErrKeyInvalid).
						Wrap(fmt.Errorf("create root: %w", err))
				}
			}
			return nil
		},
	})

	// Databases are opened and migrated from the same hook. One engine owns every connection, keyed by
	// "driver.name", so a caller resolves a database without knowing which driver backs it.
	sqlStore := engineStoreImpl.NewSQL()
	type pending struct {
		dsn        string
		driver     domainEngineStore.Driver
		migrations []string
	}
	queue := make([]pending, 0, 2)

	for _, config := range engineStoreImpl.DBConfigs(settings.Db.SQL) {
		key := domainEngineStore.DBKey(config.Driver, config.Name)
		// Checked before opening: for a file backed driver, opening is what creates the file, so a
		// duplicate entry must be rejected while it still has no side effect.
		if sqlStore.HasKey(key) {
			slog.Default().Warn("db duplicate key skipped", "group", "bootstrap", "key", key)
			continue
		}

		database, err := engineStoreImpl.OpenDB(config)
		if err != nil {
			slog.Default().Warn("db open failed", "group", "bootstrap", "name", config.Name, "err", err)
			continue
		}
		if !sqlStore.Register(key, config.Driver, database) {
			// A concurrent registration would land here; close what was opened so it cannot leak.
			slog.Default().Warn("db duplicate key skipped", "group", "bootstrap", "key", key)
			_ = database.Close()
			continue
		}
		dsn, err := config.DSNString()
		if err != nil {
			slog.Default().Warn("db migrations skipped", "group", "bootstrap", "name", config.Name, "err", err)
			continue
		}
		queue = append(queue, pending{dsn: dsn, driver: config.Driver, migrations: config.Migrations})
	}

	er.Register(&domainEngine.EngineHook{
		Engine: sqlStore,
		PreStart: func(e domainEngine.Engine) error {
			store, ok := cast.As[*engineStoreImpl.SQL](e)
			if !ok {
				return interError.Retrieve(domainEngineStore.ErrKeyInvalid).
					Wrap(fmt.Errorf("db hook: unexpected engine %T", e))
			}
			// The entry point mounts the data directory, so every migration resource is a path below it.
			appCtx := store.HookContext().EngineContext.AppCtx
			if appCtx == nil || appCtx.EmbedContext["/data"] == nil {
				slog.Default().Warn("db migrations skipped", "group", "bootstrap", "reason", "no embedded tree")
				return nil
			}
			assets := appCtx.EmbedContext["/data"]
			for index, item := range queue {
				if err := engineStoreImpl.Migrate(item.dsn, item.driver, item.migrations, assets); err != nil {
					return fmt.Errorf("migrate database %d: %w", index, err)
				}
			}
			return nil
		},
	})
}

func SetupLog(cfg domainContext.ConfigContext, er *domainRuntime.EngineRuntime) {
	// hookLog wraps a log engine so its output directories are created before it starts. Where a log file lives
	// is a bootstrap decision, so it stays here instead of inside the engine phases.
	hookLog := func(engine domainEngine.Engine, entries []engineLog.LogEntry) domainEngine.Engine {
		return &domainEngine.EngineHook{
			Engine: engine,
			PreStart: func(_ domainEngine.Engine) error {
				// Where a log file lives is decided here, so the directory is made here too: the engine answers which
				// paths are files, and this function makes room for them before the handler opens one.
				for _, target := range engineLogImpl.FileTargets(entries) {
					if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
						slog.Default().Warn("log output directory skipped", "group", "bootstrap", "path", target, "err", err)
					}
				}
				return nil
			},
		}
	}
	engines := make([]domainEngine.Engine, 0, 3)

	// Each sub-group names one engine. The contract package reads the records, so this function only decides which
	// groups to start and hands the entries over.
	logSettings := domainContext.Decode[engineLog.Config](cfg, engineLog.EntriesKey)
	if entries := logSettings.Entries(engineLog.SubDirect); len(entries) > 0 {
		options := make([]engineLogImpl.DirectOption, 0, len(entries))
		for _, entry := range entries {
			options = append(options, engineLogImpl.WithDirectEntry(entry))
		}
		engines = append(engines, hookLog(engineLogImpl.NewDirectLog(options...), entries))
	}

	if entries := logSettings.Entries(engineLog.SubFanout); len(entries) > 0 {
		options := make([]engineLogImpl.FanoutOption, 0, len(entries))
		for _, entry := range entries {
			options = append(options, engineLogImpl.WithFanoutEntry(entry))
		}
		engines = append(engines, hookLog(engineLogImpl.NewFanoutLog(options...), entries))
	}

	if entries := logSettings.Entries(engineLog.SubPattern); len(entries) > 0 {
		options := make([]engineLogImpl.PatternOption, 0, len(entries))
		for _, entry := range entries {
			options = append(options, engineLogImpl.WithPatternEntry(entry))
		}
		engines = append(engines, hookLog(engineLogImpl.NewPatternLog(options...), entries))
	}

	er.Register(engines...)
}

func SetupSetting(cfg domainContext.ConfigContext, er *domainRuntime.EngineRuntime) {
	settingSettings := domainContext.Decode[domainEngineSetting.Config](cfg, "default.runtime.engines.setting")
	layers := settingSettings.GenLayers()
	options := make([]engineSettingImpl.Option, 0, len(layers))
	for _, layer := range layers {
		options = append(options, engineSettingImpl.WithLayer(layer))
	}

	settingEngine := engineSettingImpl.NewSetting(options...)
	er.Register(&domainEngine.EngineHook{
		Engine: settingEngine,
		PreStart: func(e domainEngine.Engine) error {
			instance, ok := cast.As[*engineSettingImpl.Setting](e)
			if !ok {
				return interError.Retrieve(domainEngineSetting.ErrKeyLayerUnknown).
					Wrap(fmt.Errorf("setting hook: unexpected engine %T", e))
			}
			// Creating a layer file and reading it are bootstrap decisions, so they happen here instead of
			// inside Init.
			return instance.Prepare()
		},
	})
}

// SetupNotice registers the notice engine.
//
// The ring length is read here, not inside the engine: the document is the bootstrap's business, and the engine only
// receives the number. A value that is absent or unusable is left out, so the engine falls back to its own default.
// SetupPerformance registers the performance engine and the collectors the document names.
//
// The collectors live in internal/perf, so this is the seam the document meets: a name here becomes a producer there,
// and the engine never learns which one it was given.
func SetupPerformance(cfg domainContext.ConfigContext, er *domainRuntime.EngineRuntime) {
	settings := domainContext.Decode[enginePerformance.Config](cfg, "default.runtime.engines.performance")

	// The engine keeps the registry and the lifecycle; each collector owns its own schedule, so there is no interval to
	// hand it. What the document decides here is which groups exist and how their windows are shaped.
	engine := enginePerformanceImpl.NewPerformance()
	for _, metric := range settings.Metrics {
		group := enginePerformance.Group(metric.Group)
		shape := settings.CollectorOf(metric)
		window := perf.WindowOptions{
			Interval: shape.IntervalDuration(),
			Capacity: shape.RingCap,
		}
		keep := metric.KeepOf()

		// Built the same way every time: the group picks the constructor, the document supplies both answers.
		var collector enginePerformance.Collector
		switch group {
		case enginePerformance.GroupCPU:
			collector = perf.NewCPU().WithKeep(keep).WithWindow(window)
		case enginePerformance.GroupMem:
			collector = perf.NewMemory().WithKeep(keep).WithWindow(window)
		case enginePerformance.GroupDisk:
			collector = perf.NewDisk().WithKeep(keep).WithWindow(window)
		case enginePerformance.GroupNet:
			collector = perf.NewNetwork().WithKeep(keep).WithWindow(window)
		default:
			// A name this build does not implement is skipped rather than fatal: the document may name a group that
			// arrives in a later build, and a missing panel is smaller than an application that will not run.
			slog.Default().Warn("performance collector unknown", "group", "bootstrap", "group", metric.Group)
			continue
		}

		// A duplicate or a collector rejected after start up is reported rather than fatal: the others still produce,
		// and a missing group shows as an empty panel instead of a failed launch.
		if err := engine.Register(collector); err != nil {
			slog.Default().Warn("performance collector rejected", "group", "bootstrap", "group", group, "err", err)
		}
	}
	er.Register(engine)
}

func SetupNotice(cfg domainContext.ConfigContext, er *domainRuntime.EngineRuntime) {
	noticeSettings := domainContext.Decode[engineNotice.Config](cfg, "default.runtime.engines.notice")
	options := make([]engineNoticeImpl.NoticeOption, 0, 1)
	if noticeSettings.Buf > 0 {
		options = append(options, engineNoticeImpl.WithNoticeSize(noticeSettings.Buf))
	}
	er.Register(engineNoticeImpl.NewNotice(options...))
}
