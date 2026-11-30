package log

import (
	"context"
	"fmt"
	"sync"
)

// FilterFunc narrows a record list.
//
// This is the middleware form: the parameters a filter acts on come from the closure that built it or from the context
// that reaches it, and the filter itself holds nothing. It reads well for a filter whose parameters never change while
// records are being read, and poorly for one that has to be reconfigured while the panel is open.
type FilterFunc[T any] func(context.Context, []T) []T

// FuncChain applies filter functions in order.
//
// Each filter receives what the previous one kept, so the order decides the result and the first filter already narrows
// what the rest have to look at.
type FuncChain[T any] struct {
	filters []FilterFunc[T]
}

// NewFuncChain builds a chain over the given filters.
func NewFuncChain[T any](filters ...FilterFunc[T]) *FuncChain[T] {
	return &FuncChain[T]{filters: append([]FilterFunc[T](nil), filters...)}
}

// Then returns a chain with filters appended, leaving the receiver untouched so a shared prefix stays shared.
func (c *FuncChain[T]) Then(filters ...FilterFunc[T]) *FuncChain[T] {
	combined := make([]FilterFunc[T], 0, len(c.filters)+len(filters))
	combined = append(combined, c.filters...)
	combined = append(combined, filters...)
	return &FuncChain[T]{filters: combined}
}

// Retrieve applies every filter, in order.
func (c *FuncChain[T]) Retrieve(ctx context.Context, records []T) []T {
	for _, filter := range c.filters {
		if err := ctx.Err(); err != nil {
			return records
		}
		records = filter(ctx, records)
	}
	return records
}

// Bind turns a parameterised filter into a FilterFunc.
//
// It is the only bridge the middleware form needs: a filter is written once against its parameters, and binding them
// produces the closure the chain holds. Rebuilding the chain is how a parameter changes; that is why this form is a poor
// fit for a value edited while records are being read.
func Bind[T any, P any](fn func(P, []T) []T, params P) FilterFunc[T] {
	return func(_ context.Context, records []T) []T {
		return fn(params, records)
	}
}

// Filter narrows a record list and holds whatever it narrows by.
//
// This is the interface form: the filter owns its parameters and answers for them, so a caller can change them without
// rebuilding the chain. It costs one more type per filter, which is the trade the middleware form avoids and pays for
// elsewhere.
type Filter[T any] interface {
	Retrieve([]T) ([]T, error)
}

// FilterChain applies filters in order.
type FilterChain[T any] struct {
	filters []Filter[T]
}

// NewFilterChain builds a chain over the given filters.
func NewFilterChain[T any](filters ...Filter[T]) *FilterChain[T] {
	return &FilterChain[T]{filters: append([]Filter[T](nil), filters...)}
}

// Then returns a chain with filters appended, leaving the receiver untouched.
func (c *FilterChain[T]) Then(filters ...Filter[T]) *FilterChain[T] {
	combined := make([]Filter[T], 0, len(c.filters)+len(filters))
	combined = append(combined, c.filters...)
	combined = append(combined, filters...)
	return &FilterChain[T]{filters: combined}
}

// Retrieve applies every filter, in order.
//
// The first failure stops the chain: a filter that cannot decide has not kept anything, and continuing would return a
// list that no filter agreed on.
func (c *FilterChain[T]) Retrieve(records []T) ([]T, error) {
	for _, filter := range c.filters {
		narrowed, err := filter.Retrieve(records)
		if err != nil {
			return nil, err
		}
		records = narrowed
	}
	return records, nil
}

// BoundFilter is a filter whose parameters can be replaced while records are being read.
//
// The lock covers the parameters only, not the filtering: the call runs outside it against a copy, so a long filter does
// not block the caller that is changing what it filters by.
type BoundFilter[T any, P any] struct {
	fn func(P, []T) ([]T, error)

	mu     sync.RWMutex
	params P
}

// NewBoundFilter builds a filter over fn and its initial parameters.
func NewBoundFilter[T any, P any](params P, fn func(P, []T) ([]T, error)) *BoundFilter[T, P] {
	return &BoundFilter[T, P]{fn: fn, params: params}
}

// Set replaces the parameters used by the next read.
func (f *BoundFilter[T, P]) Set(params P) {
	f.mu.Lock()
	f.params = params
	f.mu.Unlock()
}

// Params returns the parameters the next read will use.
func (f *BoundFilter[T, P]) Params() P {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.params
}

// Retrieve implements Filter.
func (f *BoundFilter[T, P]) Retrieve(records []T) ([]T, error) {
	if f.fn == nil {
		return nil, fmt.Errorf("log filter: no function to apply")
	}
	return f.fn(f.Params(), records)
}

// AsFilter adapts a FilterFunc so the two forms can sit in one chain.
//
// The context a FilterFunc reads is not available through Filter, so the adapter passes a background one. A function that
// needs a deadline or a value has to be used through FuncChain, where the caller's context is the one it receives.
func AsFilter[T any](fn FilterFunc[T]) Filter[T] {
	return &funcFilter[T]{fn: fn}
}

// funcFilter is the adapter AsFilter answers with.
type funcFilter[T any] struct {
	fn FilterFunc[T]
}

// Retrieve implements Filter.
func (f *funcFilter[T]) Retrieve(records []T) ([]T, error) {
	if f.fn == nil {
		return nil, fmt.Errorf("log filter: no function to apply")
	}
	return f.fn(context.Background(), records), nil
}
