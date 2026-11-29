package bus

// EventHandler handles one event payload.
type EventHandler func(any)

type Bus interface {
	On(string, EventHandler)
	Emit(string, any)
}
