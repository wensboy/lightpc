package bootstrap

import (
	"strings"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	domainApp "github.com/wensboy/lightpc/backend/domain/app"
	domainBus "github.com/wensboy/lightpc/backend/domain/bus"
	domainConfig "github.com/wensboy/lightpc/backend/domain/config"
	domainContext "github.com/wensboy/lightpc/backend/domain/context"
	domainEngine "github.com/wensboy/lightpc/backend/domain/engine"
	domainRuntime "github.com/wensboy/lightpc/backend/domain/runtime"
	domainService "github.com/wensboy/lightpc/backend/domain/service"
	"github.com/wensboy/lightpc/backend/internal/cast"
	"github.com/wensboy/lightpc/backend/internal/config"
	interError "github.com/wensboy/lightpc/backend/internal/error"
)

func SetupConfig(eCtx domainContext.EmbedContext) *config.Config {
	fileSource := config.NewFileSource()
	fileSource.Parse(domainContext.FsContext{
		Paths: []string{
			"data/conf/default.json",
			"data/conf/errors.json",
		},
		Fs: eCtx["/data"],
	})
	envSource := config.NewEnvSource().WithPrefix("LIGHTPC_")
	envSource.Export(domainContext.FsContext{
		Paths: []string{
			"data/.env",
		},
		Fs: eCtx["/data"],
	})
	flagSource := config.NewFlagSource()
	err := flagSource.ParseCommand(domainContext.FsContext{
		Paths: []string{
			"data/conf/command.json",
		},
		Fs: eCtx["/data"],
	})
	if err != nil {
		panic(err)
	}
	// The start instant is registered rather than configured: nothing in the document can know when this process began,
	// and every reader that needs it - the log boundary, for one - asks the same key. The registry holds values that come
	// from the process itself, which is why this does not go through a source.
	return config.NewConfig().
		WithSources(flagSource, envSource, fileSource).
		WithRegistry(map[string]any{
			domainConfig.ExtraProcStartTime: time.Now().UnixMilli(),
		})
}

func SetupApp(cfg domainContext.ConfigContext, opt application.Options) *application.App {
	if value, ok := cfg.Lookup("default.application.name"); ok {
		if name, ok := cast.As[string](value); ok {
			opt.Name = name
		}
	}
	if value, ok := cfg.Lookup("default.application.description"); ok {
		if description, ok := cast.As[string](value); ok {
			opt.Description = description
		}
	}
	var enableDevTools, disableDefaultCtxMenu bool
	if value, ok := cfg.Lookup("default.application.enableDevTools"); ok {
		if v, ok := cast.As[bool](value); ok {
			enableDevTools = v
		}
	}
	if value, ok := cfg.Lookup("default.application.disableDefaultContextMenu"); ok {
		if v, ok := cast.As[bool](value); ok {
			disableDefaultCtxMenu = v
		}
	}
	app := application.New(opt)
	windowOptions := application.WebviewWindowOptions{
		Title: opt.Name,
		// A release build disables both by default, which leaves no way to inspect the interface.
		DevToolsEnabled:            enableDevTools,
		DefaultContextMenuDisabled: disableDefaultCtxMenu,
	}
	if value, ok := cfg.Lookup("default.application.window.width"); ok {
		if width, ok := cast.As[int](value); ok {
			windowOptions.Width = width
		}
	}
	if value, ok := cfg.Lookup("default.application.window.height"); ok {
		if height, ok := cast.As[int](value); ok {
			windowOptions.Height = height
		}
	}
	app.Window.NewWithOptions(windowOptions)
	return app
}

func SetupErrors(cfg domainContext.ConfigContext) domainContext.ErrorContext {
	errorContext := make(domainContext.ErrorContext)
	value, ok := cfg.Lookup("errors")
	if !ok {
		return errorContext
	}
	groups, ok := cast.To[map[string]any](value)
	if !ok {
		return errorContext
	}
	for groupName, group := range groups {
		definition, ok := cast.To[map[string]any](group)
		if !ok {
			continue
		}
		items, ok := cast.To[[]any](definition["definition"])
		if !ok {
			continue
		}
		for _, item := range items {
			record, ok := cast.To[map[string]any](item)
			if !ok {
				continue
			}
			code, codeOK := cast.To[string](record["code"])
			kind, kindOK := cast.To[string](record["kind"])
			if !codeOK || !kindOK {
				continue
			}
			errorContext[code] = kind
			if groupName == "root" {
				interError.Register(
					interError.KeyInternalPrefix+strings.ToLower(strings.Join(strings.Fields(kind), "_")),
					interError.New(interError.Option{Code: code, Kind: kind, Msg: kind}),
				)
			}
		}
	}
	return errorContext
}

// SetupEventHandle defines the event wiring of the three runtimes.
//
// ar owns the events that make the interface render again and forwards them to the webview. er keeps
// engine traffic inside the engine bus and restarts a failed engine. sr keeps service traffic inside the
// service bus. All three share one bus, so an event published by one layer is visible to the others.
func SetupEventHandle(ar *domainRuntime.AppRuntime, er *domainRuntime.EngineRuntime, sr *domainRuntime.ServiceRuntime) {
	ar.WithEventFn(func(aec domainApp.AppEventContext) {
		if aec.App == nil {
			return
		}
		for _, name := range domainBus.UiEvents {
			aec.Ebus.On(name, func(payload any) {
				aec.App.Event.Emit(name, payload)
			})
		}
	})

	er.WithEventFn(func(eec domainEngine.EngineEventContext) {
		for _, name := range domainBus.EngineOpaqueEvents {
			eec.Ebus.On(name, func(payload any) {
				if eec.AppEbus == nil {
					return
				}
				eec.AppEbus.Emit(name, payload)
			})
		}
		eec.Ebus.On(domainBus.EventEngineError, func(payload any) {
			// One assertion, the same shape the setting handlers use: the emitter sends a named payload, so a listener
			// casts to it instead of decoding a map field by field.
			event, ok := cast.As[domainEngine.EngineStatePayload](payload)
			if !ok {
				return
			}
			// A failed lifecycle is the one fault nobody asked for: there is no form whose field could show it and no
			// call whose rejection could carry it. It becomes a notice, which outlives the engine that failed.
			announceEngineFailure(er, event)

			engine, ok := eec.Engines[domainEngine.EngineDep(event.Group, event.Name)]
			if !ok {
				return
			}
			_ = engine.Restart()
		})
	})

	sr.WithEventFn(func(sec domainService.ServiceEventContext) {
		// Services already act on their own events, but an expiry has to reach the interface. The service bus
		// is a different bus from the app one, so the event is re-published there; the app runtime forwards
		// every name in UiEvents to the webview, which is where the layout listens.
		for _, name := range domainBus.ServiceOpaqueEvents {
			sec.Ebus.On(name, func(payload any) {
				if sec.AppEbus == nil {
					return
				}
				sec.AppEbus.Emit(name, payload)
			})
		}

	})
}
