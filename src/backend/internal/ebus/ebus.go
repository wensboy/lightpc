package ebus

import (
	"sync"

	domainBus "github.com/wensboy/lightpc/backend/domain/bus"
)

// EventBus delivers payloads to the handlers subscribed to a name.
type EventBus struct {
	mu sync.RWMutex

	registry map[string][]domainBus.EventHandler
}

func NewEventBus() *EventBus {
	return &EventBus{
		registry: make(map[string][]domainBus.EventHandler),
	}
}

// On subscribes to an event.
func (eb *EventBus) On(e string, eh domainBus.EventHandler) {
	eb.mu.Lock()
	eb.registry[e] = append(eb.registry[e], eh)
	eb.mu.Unlock()
}

// Emit delivers a payload to every handler of that event.
func (eb *EventBus) Emit(e string, payload any) {
	eb.mu.RLock()
	handlers := append([]domainBus.EventHandler(nil), eb.registry[e]...)
	eb.mu.RUnlock()
	for _, eh := range handlers {
		eh(payload)
	}
}
