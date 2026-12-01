package engine

import (
	domainBus "github.com/wensboy/lightpc/backend/domain/bus"
	domainContext "github.com/wensboy/lightpc/backend/domain/context"
)

const (
	EnginePending EngineState = "pending" // 等待
	EngineInit    EngineState = "init"    // 创建
	EngineReady   EngineState = "ready"   // 就绪
	EngineRunning EngineState = "running" // 运行
	EngineStopped EngineState = "stopped" // 停止
	EngineError   EngineState = "error"   // 错误
)

type EngineState string

// EngineStatePayload is the payload of every lifecycle event - init, start, ready, stop and error.
//
// One type rather than one per event: all five report the same three facts about the same thing, and a listener that
// switches on the event name reads them identically. A payload is named after what crossed the bus, never after a dto,
// and it is emitted by reference so the interface can assert one concrete type instead of decoding a map.
type EngineStatePayload struct {
	Group string `json:"group"`
	Name  string `json:"name"`
	State string `json:"state"`
}

// EngineContext carries what an engine needs while it initialises.
type EngineContext struct {
	AppCtx  *domainContext.AppContext
	Ebus    domainBus.Bus
	Engines map[string]Engine // 依赖过滤暴露引擎依赖的引擎.
}

// EngineEventContext is what an event handler receives from the engine layer.
type EngineEventContext struct {
	Engines map[string]Engine
	Ebus    domainBus.Bus
	AppEbus domainBus.Bus // 向 app runtime 抛出事件
}

// Engine is what every engine implements: a lifecycle plus whatever it exposes to services.
type Engine interface {
	Group() string // 引擎组
	Name() string  // 实例名称
	Deps() []string

	State() EngineState // state 状态机, 用于判断并处理 engine
	// Resource returns what the engine holds under key. The engine decides the shape, the caller casts it; a key it does
	// not serve answers false rather than an error, because a resource is looked up, not requested.
	Resource(key string) (any, bool)

	// Init takes what the engine was handed and settles at init, or reports error. Nothing is checked beyond what it
	// takes: a resource that has not arrived yet is not a fault of this phase.
	Init(EngineContext) error
	// Ready answers whether what Init took is usable, and reaches ready or reports error. It keeps to the minimum that
	// makes every later call meaningless - a key value that never arrived - because everything else is answered by the
	// call that needs it, and a start hook may run between the two phases.
	Ready() error
	// Start brings up whatever runs on its own, and may only follow ready.
	Start() error
	Restart() error
	Stop() error
}

// EngineHook wraps an engine to expose explicit lifecycle hooks. A nil callback is a no-op, so a caller
// only provides the hooks it needs.
type EngineHook struct {
	Engine
	PreStart  func(Engine) error
	PostStart func(Engine) error
	PreStop   func(Engine) error
	PostStop  func(Engine) error
}

// Start implements Engine: the pre hook runs before the engine starts and the post hook after it
// succeeded, so a failing start skips the post hook.
func (eh *EngineHook) Start() error {
	if err := callHook(eh.PreStart, eh.Engine); err != nil {
		return err
	}
	if err := eh.Engine.Start(); err != nil {
		return err
	}
	if err := callHook(eh.PostStart, eh.Engine); err != nil {
		return err
	}
	return nil
}

// Stop implements Engine and mirrors Start: a failing stop skips the post hook.
func (eh *EngineHook) Stop() error {
	if err := callHook(eh.PreStop, eh.Engine); err != nil {
		return err
	}
	if err := eh.Engine.Stop(); err != nil {
		return err
	}
	if err := callHook(eh.PostStop, eh.Engine); err != nil {
		return err
	}
	return nil
}

// Unwrap exposes the engine a hook wraps, so a consumer that needs the concrete type reaches the engine
// instead of the wrapper.
func (eh *EngineHook) Unwrap() Engine {
	return eh.Engine
}

// Unwrap strips every hook wrapper from engine. A consumer that resolves the concrete implementation, such
// as a service casting to a file store, therefore works whether or not the engine is hooked.
func Unwrap(engine Engine) Engine {
	for {
		hook, ok := engine.(interface{ Unwrap() Engine })
		if !ok {
			return engine
		}
		inner := hook.Unwrap()
		if inner == nil {
			return engine
		}
		engine = inner
	}
}

// EngineDep composes the dependency key of an engine with the same algorithm the registry uses.
// An empty group yields an empty key, an empty name yields the group, otherwise it is group.name.
func EngineDep(group, name string) string {
	switch {
	case group == "":
		return ""
	case name == "":
		return group
	default:
		return group + "." + name
	}
}

// callHook runs hook with engine when the hook is set.
func callHook(hook func(Engine) error, engine Engine) error {
	if hook != nil {
		return hook(engine)
	}
	return nil
}
