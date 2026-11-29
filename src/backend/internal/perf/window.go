package perf

import (
	"errors"
	"fmt"
	"sync"
	"time"
)

// WindowOptions is the shape a caller asks a window to take.
//
// A struct rather than two more parameters: every collector takes the same pair, and a third would otherwise mean editing
// four signatures to add something none of them interpret.
type WindowOptions struct {
	// Interval is how often the window samples. Zero keeps the package default.
	Interval time.Duration
	// Capacity is how many readings the window keeps. Zero keeps the package default.
	Capacity int
}

// applyWindow sets the options a caller actually chose, leaving the rest at their defaults.
//
// A function rather than a method: Go methods cannot carry type parameters, and the window is generic.
func applyWindow[T any](options WindowOptions, window *WindowCollector[T]) *WindowCollector[T] {
	if options.Capacity > 0 {
		window = window.WithCapacity(options.Capacity)
	}
	if options.Interval > 0 {
		window = window.WithInterval(options.Interval)
	}
	return window
}

// Window errors.
var (
	// ErrNoYield reports a window started without a producer: there would be nothing to sample.
	ErrNoYield = errors.New("window: no yield function")
	// ErrInvalidWindow reports a capacity or interval that cannot be honoured.
	ErrInvalidWindow = errors.New("window: capacity and interval must be positive")
)

// WindowState is the lifecycle of a window collector.
type WindowState uint8

const (
	// WindowPending is a collector that was built but never started.
	WindowPending WindowState = iota
	// WindowRunning samples on its interval.
	WindowRunning
	// WindowPaused holds what it already collected and samples nothing.
	WindowPaused
	// WindowStopped holds nothing.
	WindowStopped
)

// defaultWindowCapacity is how many readings a window keeps when nobody says otherwise.
//
// Sixty is one minute at the default interval: long enough for a panel to draw a trend, short enough that the memory a
// window costs stays flat instead of growing with uptime.
const defaultWindowCapacity = 60

// defaultWindowInterval is how often a window samples when nobody says otherwise.
const defaultWindowInterval = time.Second

// WindowCollector samples a value on an interval and keeps the most recent readings in a ring.
//
// It knows nothing about groups, metrics or the engine: it produces a T, stores it, and hands the stored values back
// oldest first. Everything that gives a reading meaning - which group it belongs to, how it is named, whether it becomes
// one metric or several - belongs to the wrapper that owns the window. That split is what lets the same buffer serve a
// counter, a percentage and a struct without knowing which it holds.
type WindowCollector[T any] struct {
	capacity int
	interval time.Duration
	yield    func() (T, error)

	mu     sync.RWMutex
	ring   []T
	next   int
	filled int
	state  WindowState
	done   chan struct{}
	// adjust carries an interval change to the running loop. A ticker cannot be resized from outside the goroutine that
	// owns it, so the new value travels here instead of being written directly.
	adjust chan time.Duration
}

// NewWindowCollector builds a stopped window with room for a minute of readings.
func NewWindowCollector[T any]() *WindowCollector[T] {
	return &WindowCollector[T]{
		capacity: defaultWindowCapacity,
		interval: defaultWindowInterval,
		ring:     make([]T, defaultWindowCapacity),
		state:    WindowPending,
	}
}

// WithCapacity sets how many readings the window keeps. It returns the collector so the calls chain.
//
// A capacity change while running drops what was collected: the ring is rebuilt, and keeping half of an old shape would
// leave the window with a boundary nothing explains.
func (c *WindowCollector[T]) WithCapacity(capacity int) *WindowCollector[T] {
	if capacity <= 0 {
		return c
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if capacity == c.capacity {
		return c
	}
	c.capacity = capacity
	c.ring = make([]T, capacity)
	c.next = 0
	c.filled = 0
	return c
}

// WithInterval sets the sampling period. It returns the collector so the calls chain.
//
// A running window is resized in place: the loop is told the new value rather than being restarted, so a change does not
// cost the readings already collected.
func (c *WindowCollector[T]) WithInterval(interval time.Duration) *WindowCollector[T] {
	if interval <= 0 {
		return c
	}

	c.mu.Lock()
	c.interval = interval
	running := c.state == WindowRunning
	adjust := c.adjust
	c.mu.Unlock()

	if running && adjust != nil {
		// The loop may have stopped between the two reads; a send that nobody receives would block, so it is dropped
		// rather than allowed to hang the caller.
		select {
		case adjust <- interval:
		default:
		}
	}
	return c
}

// WithYield sets the producer the window calls on each tick. It returns the collector so the calls chain.
func (c *WindowCollector[T]) WithYield(yield func() (T, error)) *WindowCollector[T] {
	c.mu.Lock()
	c.yield = yield
	c.mu.Unlock()
	return c
}

// State reports where the window is in its lifecycle.
func (c *WindowCollector[T]) State() WindowState {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.state
}

// Start begins sampling and takes one reading immediately.
//
// The first reading is not deferred to the first tick: a panel that opens right after start would otherwise show an
// empty window for a whole interval, which reads as a broken collector rather than a young one.
func (c *WindowCollector[T]) Start() error {
	c.mu.Lock()
	if c.state == WindowRunning {
		c.mu.Unlock()
		return nil
	}
	if c.yield == nil {
		c.mu.Unlock()
		return ErrNoYield
	}
	if c.capacity <= 0 || c.interval <= 0 {
		c.mu.Unlock()
		return fmt.Errorf("%w: capacity %d, interval %s", ErrInvalidWindow, c.capacity, c.interval)
	}
	if len(c.ring) != c.capacity {
		c.ring = make([]T, c.capacity)
		c.next = 0
		c.filled = 0
	}

	done := make(chan struct{})
	adjust := make(chan time.Duration, 1)
	c.done = done
	c.adjust = adjust
	c.state = WindowRunning
	interval := c.interval
	c.mu.Unlock()

	c.sample()
	go c.loop(done, adjust, interval)
	return nil
}

// Pause stops sampling and keeps what was collected.
func (c *WindowCollector[T]) Pause() error {
	c.mu.Lock()
	if c.state != WindowRunning {
		c.mu.Unlock()
		return nil
	}
	done := c.done
	c.done = nil
	c.adjust = nil
	c.state = WindowPaused
	c.mu.Unlock()

	close(done)
	return nil
}

// Stop ends sampling and drops what was collected.
func (c *WindowCollector[T]) Stop() error {
	c.mu.Lock()
	done := c.done
	c.done = nil
	c.adjust = nil
	c.state = WindowStopped
	c.ring = make([]T, c.capacity)
	c.next = 0
	c.filled = 0
	c.mu.Unlock()

	if done != nil {
		close(done)
	}
	return nil
}

// Restart drops what was collected and samples again from now.
func (c *WindowCollector[T]) Restart() error {
	if err := c.Stop(); err != nil {
		return err
	}
	return c.Start()
}

// Collect returns the window oldest first.
//
// The order is the one a trend is drawn in. A caller that only wants the current value reads the last element instead of
// reversing this one.
func (c *WindowCollector[T]) Collect() ([]T, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.state == WindowPending {
		return nil, fmt.Errorf("%w: never started", ErrInvalidWindow)
	}
	if c.filled == 0 {
		return []T{}, nil
	}

	readings := make([]T, 0, c.filled)
	// The oldest reading sits one past the write cursor once the ring wrapped, and at the start before that.
	start := c.next - c.filled
	if start < 0 {
		start += c.capacity
	}
	for offset := 0; offset < c.filled; offset++ {
		readings = append(readings, c.ring[(start+offset)%c.capacity])
	}
	return readings, nil
}

// Latest returns the most recent reading and whether there is one.
func (c *WindowCollector[T]) Latest() (T, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.filled == 0 {
		var empty T
		return empty, false
	}

	index := c.next - 1
	if index < 0 {
		index += c.capacity
	}
	return c.ring[index], true
}

// loop samples until the window is stopped, resizing the ticker whenever a new interval arrives.
func (c *WindowCollector[T]) loop(done <-chan struct{}, adjust <-chan time.Duration, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-done:
			return
		case next := <-adjust:
			if next > 0 {
				ticker.Reset(next)
			}
		case <-ticker.C:
			c.sample()
		}
	}
}

// sample takes one reading and appends it to the ring.
//
// A failed read is skipped rather than stored: a zero in the window would draw as a dip to the bottom, which is a claim
// the collector cannot make.
func (c *WindowCollector[T]) sample() {
	c.mu.RLock()
	yield := c.yield
	capacity := c.capacity
	state := c.state
	c.mu.RUnlock()
	if yield == nil || state != WindowRunning {
		return
	}

	value, err := yield()
	if err != nil {
		return
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state != WindowRunning || len(c.ring) != capacity {
		// The window was stopped or resized while the producer ran; the reading belongs to neither shape.
		return
	}
	c.ring[c.next] = value
	c.next = (c.next + 1) % capacity
	if c.filled < capacity {
		c.filled++
	}
}
