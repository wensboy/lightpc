package async

import (
	"context"
	"fmt"
	"runtime/debug"
	"sync"
)

// Future is a handle to a task that will produce a value and an error.
//
// Every method is safe for concurrent use, and every read returns the same result.
type Future[T any] interface {
	// Get blocks until the task finishes.
	Get() (T, error)

	// GetContext waits, but gives up when ctx ends first; the task itself keeps running.
	GetContext(ctx context.Context) (T, error)

	// TryGet reports the result without waiting; ok is false while the task runs.
	TryGet() (val T, err error, ok bool)

	// Done closes when the task finishes, so it composes with select.
	Done() <-chan struct{}

	// Cancel asks the task to stop. Whether it stops depends on fn watching its ctx.
	Cancel()
}

// Scope runs a group of tasks that share a lifetime.
//
// The first non-nil error cancels Context, and Wait returns that error.
type Scope interface {
	// Context is the lifetime the children share; it is cancelled by the first failure or by Wait.
	Context() context.Context

	// Go starts a child task. A panic becomes an error that takes part in the failure. Call it before Wait.
	Go(fn func(context.Context) error)

	// Wait blocks until every child finishes and returns the first error. Context is cancelled by then.
	Wait() error
}

// New derives a cancellable context from parent and runs fn in a goroutine. A nil parent means context.Background.
func New[T any](parent context.Context, fn func(context.Context) (T, error)) Future[T] {
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	f := &future[T]{
		done:   make(chan struct{}),
		cancel: cancel,
	}

	go func() {
		defer cancel()
		defer close(f.done)
		defer func() {
			if r := recover(); r != nil {
				f.err = fmt.Errorf("async: panic: %v\n%s", r, debug.Stack())
			}
		}()

		f.val, f.err = fn(ctx)
	}()

	return f
}

// NewScope creates a Scope. A nil parent means context.Background.
func NewScope(parent context.Context) Scope {
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	return &scope{
		ctx:    ctx,
		cancel: cancel,
	}
}

// All runs every task at once. One failure cancels the rest and is returned; otherwise the results keep the input order.
func All[T any](ctx context.Context, fns ...func(context.Context) (T, error)) ([]T, error) {
	sc := NewScope(ctx)
	out := make([]T, len(fns))

	for i, fn := range fns {
		sc.Go(func(c context.Context) error {
			v, err := fn(c)
			if err != nil {
				return err
			}
			out[i] = v
			return nil
		})
	}

	if err := sc.Wait(); err != nil {
		return nil, err
	}
	return out, nil
}

// Race runs every task and returns whichever finishes first, success or not, cancelling the rest.
func Race[T any](ctx context.Context, fns ...func(context.Context) (T, error)) (T, error) {
	var zero T
	if len(fns) == 0 {
		return zero, nil
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	type result struct {
		v   T
		err error
	}
	ch := make(chan result, len(fns))

	for _, fn := range fns {
		fn := fn
		go func() {
			defer func() {
				if r := recover(); r != nil {
					var zv T
					ch <- result{zv, fmt.Errorf("async: race panic: %v", r)}
				}
			}()
			v, err := fn(ctx)
			ch <- result{v, err}
		}()
	}

	select {
	case r := <-ch:
		return r.v, r.err
	case <-ctx.Done():
		return zero, ctx.Err()
	}
}

// future is the only Future implementation; done closing is what "finished" means.
type future[T any] struct {
	done   chan struct{}
	val    T
	err    error
	cancel context.CancelFunc
}

// Get implements Future.Get.
func (f *future[T]) Get() (T, error) {
	<-f.done
	return f.val, f.err
}

// GetContext implements Future.GetContext.
func (f *future[T]) GetContext(ctx context.Context) (T, error) {
	select {
	case <-f.done:
		return f.val, f.err
	case <-ctx.Done():
		var zero T
		return zero, ctx.Err()
	}
}

// TryGet implements Future.TryGet.
func (f *future[T]) TryGet() (val T, err error, ok bool) {
	select {
	case <-f.done:
		return f.val, f.err, true
	default:
		return val, err, false
	}
}

// Done implements Future.Done.
func (f *future[T]) Done() <-chan struct{} {
	return f.done
}

// Cancel implements Future.Cancel.
func (f *future[T]) Cancel() {
	f.cancel()
}

// scope is the only Scope implementation.
type scope struct {
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	mu     sync.Mutex
	err    error
}

// Context implements Scope.Context.
func (s *scope) Context() context.Context {
	return s.ctx
}

// Go implements Scope.Go.
func (s *scope) Go(fn func(context.Context) error) {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer func() {
			if r := recover(); r != nil {
				s.fail(fmt.Errorf("async: scope panic: %v\n%s", r, debug.Stack()))
			}
		}()
		if err := fn(s.ctx); err != nil {
			s.fail(err)
		}
	}()
}

// Wait implements Scope.Wait.
func (s *scope) Wait() error {
	s.wg.Wait()
	s.cancel()

	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

// fail records the first error and cancels; later ones are dropped so the reported cause stays the original.
func (s *scope) fail(err error) {
	s.mu.Lock()
	first := s.err == nil
	if first {
		s.err = err
	}
	s.mu.Unlock()

	if first {
		s.cancel()
	}
}
