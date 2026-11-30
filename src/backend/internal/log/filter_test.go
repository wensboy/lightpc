package log

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// keepMatching is the shape most filters take: a parameter says what passes, and the filter keeps it.
func keepMatching(prefix string, records []string) []string {
	kept := make([]string, 0, len(records))
	for _, record := range records {
		if strings.HasPrefix(record, prefix) {
			kept = append(kept, record)
		}
	}
	return kept
}

func TestFuncChainAppliesInOrder(t *testing.T) {
	// The second filter only sees what the first kept, so the order decides the result.
	chain := NewFuncChain(
		FilterFn(keepMatching, "a"),
		FilterFn(keepMatching, "ab"),
	)

	kept := chain.Retrieve(context.Background(), []string{"ab", "ac", "b"})
	if len(kept) != 1 || kept[0] != "ab" {
		t.Fatalf("kept = %v", kept)
	}
}

func TestFuncChainThenLeavesTheReceiverUntouched(t *testing.T) {
	// A shared prefix stays shared: the base chain keeps answering as it did.
	base := NewFuncChain(FilterFn(keepMatching, "a"))
	narrowed := base.Append(FilterFn(keepMatching, "ab"))

	records := []string{"ab", "ac"}
	if kept := base.Retrieve(context.Background(), records); len(kept) != 2 {
		t.Fatalf("base kept = %v", kept)
	}
	if kept := narrowed.Retrieve(context.Background(), records); len(kept) != 1 {
		t.Fatalf("narrowed kept = %v", kept)
	}
}

func TestFuncChainStopsWhenTheContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	chain := NewFuncChain(FilterFn(keepMatching, "a"))
	kept := chain.Retrieve(ctx, []string{"ab", "ac"})

	// Nothing further is applied, and what arrived is handed back as it came: a caller that cancelled is about to throw
	// the answer away anyway.
	if len(kept) != 2 {
		t.Fatalf("kept = %v", kept)
	}
}

func TestBoundFilterFollowsItsParameters(t *testing.T) {
	// This is the form the service uses: the panel stays open, and the parameters change while it reads.
	filter := NewBoundFilter("a", func(prefix string, records []string) ([]string, error) {
		return keepMatching(prefix, records), nil
	})

	records := []string{"ab", "b"}
	if kept, _ := filter.Retrieve(records); len(kept) != 1 {
		t.Fatalf("kept = %v", kept)
	}

	filter.Set("b")
	if kept, _ := filter.Retrieve(records); len(kept) != 1 || kept[0] != "b" {
		t.Fatalf("kept after set = %v", kept)
	}
	if filter.Params() != "b" {
		t.Fatalf("params = %q", filter.Params())
	}
}

func TestFilterChainStopsAtTheFirstFailure(t *testing.T) {
	// A filter that cannot decide has kept nothing; continuing would return a list no filter agreed on.
	failing := NewBoundFilter(0, func(_ int, _ []string) ([]string, error) {
		return nil, errors.New("cannot decide")
	})

	chain := NewFilterChain[string](
		FilterFn(keepMatching, "a"),
		failing,
		FilterFn(keepMatching, "ab"),
	)

	if _, err := chain.Retrieve([]string{"ab"}); err == nil {
		t.Fatal("the chain must report the failure")
	}
}

func TestAFilterFuncAnswersTheInterface(t *testing.T) {
	// The middleware form needs no adapter: a function already satisfies Filter, which is what lets both forms sit in one
	// chain without a wrapper.
	var filter Filter[string] = FilterFn(keepMatching, "a")

	kept, err := filter.Retrieve([]string{"ab", "b"})
	if err != nil {
		t.Fatal(err)
	}
	if len(kept) != 1 || kept[0] != "ab" {
		t.Fatalf("kept = %v", kept)
	}
}

func TestBoundFilterIsSafeToReconfigureWhileReading(t *testing.T) {
	// The panel reads on a timer while the settings dialog writes the parameters; that is the one concurrency this file
	// has to survive, so it is exercised rather than argued about.
	filter := NewBoundFilter("a", func(prefix string, records []string) ([]string, error) {
		return keepMatching(prefix, records), nil
	})

	records := []string{"ab", "b", "ac"}
	stop := make(chan struct{})
	done := make(chan struct{})

	go func() {
		defer close(done)
		prefixes := []string{"a", "b"}
		for index := 0; ; index++ {
			select {
			case <-stop:
				return
			default:
				filter.Set(prefixes[index%len(prefixes)])
			}
		}
	}()

	for range 200 {
		if _, err := filter.Retrieve(records); err != nil {
			t.Fatal(err)
		}
	}
	close(stop)
	<-done
}
