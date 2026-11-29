package bootstrap

import (
	"fmt"

	domainEngine "github.com/wensboy/lightpc/backend/domain/engine"
	engineNotice "github.com/wensboy/lightpc/backend/domain/engine/notice"
	domainRuntime "github.com/wensboy/lightpc/backend/domain/runtime"
	"github.com/wensboy/lightpc/backend/internal/cast"
)

// announceEngineFailure reports a failed lifecycle through the notice engine.
//
// A failure here is the one fault nobody asked for: the person clicked nothing, so there is no form whose field could show
// it and no rejected call whose message could carry it. It becomes a notice, which outlives the engine that failed.
//
// The dependency is resolved at the moment of failure rather than held: the notice engine may still be initialising when
// the subscription is registered, and a failure it never saw is better reported than a crash on a nil client.
func announceEngineFailure(er *domainRuntime.EngineRuntime, event domainEngine.EngineStatePayload) {
	candidates := er.Engine(domainEngine.GroupNotice, domainEngine.NameNotice)
	if len(candidates) == 0 {
		return
	}
	notices, ok := cast.As[engineNotice.Client](candidates[0])
	if !ok {
		return
	}

	_, _ = notices.Notify(engineNotice.Input{
		Level:   engineNotice.LevelError,
		Title:   fmt.Sprintf("引擎异常: %s/%s", event.Group, event.Name),
		Content: fmt.Sprintf("状态 %s, 已尝试自动重启", event.State),
		Source:  "engine." + event.Group,
	})
}
