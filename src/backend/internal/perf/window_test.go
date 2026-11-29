package perf

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// counter yields an increasing number, which makes the order of the window readable in a test.
func counter(next *int) func() (int, error) {
	return func() (int, error) {
		*next++
		return *next, nil
	}
}

// waitFor polls until the window holds at least count readings, or fails.
//
// The window samples on its own goroutine, so a test cannot know when a tick has run; polling is the only way to wait for
// it without reaching into the collector's internals.
func waitFor(t *testing.T, window *WindowCollector[int], count int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		readings, err := window.Collect()
		if err != nil {
			t.Fatal(err)
		}
		if len(readings) >= count {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("window never reached %d readings", count)
}

func TestWindowKeepsTheNewestReadingsOldestFirst(t *testing.T) {
	next := 0
	window := NewWindowCollector[int]().
		WithCapacity(3).
		WithInterval(10 * time.Millisecond).
		WithYield(counter(&next))
	if err := window.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = window.Stop() }()

	// The window can never hold more than its capacity, so the wait is for a full window, not for five readings.
	waitFor(t, window, 3)

	readings, err := window.Collect()
	if err != nil {
		t.Fatal(err)
	}
	if len(readings) != 3 {
		t.Fatalf("readings = %v", readings)
	}
	for index := 1; index < len(readings); index++ {
		if readings[index] <= readings[index-1] {
			t.Fatalf("readings are not oldest first: %v", readings)
		}
	}
	// Whatever the newest counter reached, it is the last element and it is past the oldest still held.
	if latest, found := window.Latest(); !found || readings[len(readings)-1] != latest {
		t.Fatalf("the newest reading is not last: %v, latest %d", readings, latest)
	}
}

func TestWindowStartSamplesImmediately(t *testing.T) {
	// A panel that opens right after start would otherwise show nothing for a whole interval, which reads as a broken
	// collector rather than a young one.
	next := 0
	window := NewWindowCollector[int]().
		WithInterval(time.Hour).
		WithYield(counter(&next))
	if err := window.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = window.Stop() }()

	if _, found := window.Latest(); !found {
		t.Fatal("start must take one reading")
	}
}

func TestWindowPauseKeepsWhatStopDrops(t *testing.T) {
	next := 0
	window := NewWindowCollector[int]().
		WithCapacity(4).
		WithInterval(10 * time.Millisecond).
		WithYield(counter(&next))
	if err := window.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, window, 2)

	if err := window.Pause(); err != nil {
		t.Fatal(err)
	}
	paused, err := window.Collect()
	if err != nil {
		t.Fatal(err)
	}
	if len(paused) == 0 {
		t.Fatal("pause must keep what was collected")
	}
	if state := window.State(); state != WindowPaused {
		t.Fatalf("state = %v", state)
	}

	// Nothing arrives while paused: the readings are the same ones a moment later.
	time.Sleep(40 * time.Millisecond)
	still, err := window.Collect()
	if err != nil {
		t.Fatal(err)
	}
	if len(still) != len(paused) {
		t.Fatalf("a paused window sampled: %d then %d", len(paused), len(still))
	}

	if err := window.Stop(); err != nil {
		t.Fatal(err)
	}
	stopped, err := window.Collect()
	if err != nil {
		t.Fatal(err)
	}
	if len(stopped) != 0 {
		t.Fatalf("stop must drop what was collected: %v", stopped)
	}
}

func TestWindowResizesWhileRunning(t *testing.T) {
	next := 0
	window := NewWindowCollector[int]().
		WithCapacity(8).
		WithInterval(20 * time.Millisecond).
		WithYield(counter(&next))
	if err := window.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = window.Stop() }()

	// A faster interval has to take effect without a restart: the readings already collected stay.
	window.WithInterval(5 * time.Millisecond)
	waitFor(t, window, 6)

	if err := window.Pause(); err != nil {
		t.Fatal(err)
	}
	if state := window.State(); state != WindowPaused {
		t.Fatalf("state = %v", state)
	}
}

func TestWindowRefusesToStartWithoutAYield(t *testing.T) {
	window := NewWindowCollector[int]()
	if err := window.Start(); !errors.Is(err, ErrNoYield) {
		t.Fatalf("err = %v", err)
	}
}

func TestWindowSkipsAFailedRead(t *testing.T) {
	// A zero in the window would draw as a dip to the bottom, which is a claim the collector cannot make.
	// The flag is read by the sampling goroutine, so it travels as an atomic rather than as a plain bool.
	var fail atomic.Bool
	fail.Store(true)
	window := NewWindowCollector[int]().
		WithInterval(10 * time.Millisecond).
		WithYield(func() (int, error) {
			if fail.Load() {
				return 0, errors.New("read failed")
			}
			return 42, nil
		})
	if err := window.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = window.Stop() }()

	if _, found := window.Latest(); found {
		t.Fatal("a failed read must not be stored")
	}

	fail.Store(false)
	waitFor(t, window, 1)
	if value, found := window.Latest(); !found || value != 42 {
		t.Fatalf("latest = %d, %v", value, found)
	}
}
