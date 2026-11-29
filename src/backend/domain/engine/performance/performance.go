package performance

// Client is the surface a caller depends on.
type Client interface {
	// Groups lists the groups a collector is registered for, in registration order.
	Groups() []Group
	// Register adds a collector. It must be called before the engine starts.
	Register(collector Collector) error
	// Collector returns the producer registered for a group, so a caller can read it without the engine mediating every
	// sample. The engine routes; it does not measure, and a read path through it would only add a copy.
	Collector(group Group) (Collector, bool)
}
