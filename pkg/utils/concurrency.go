package utils

import (
	"context"
	"runtime"
	"sync"
)

// DefaultConcurrency returns the default bounded worker count: min(max(GOMAXPROCS*2, 4), 16).
func DefaultConcurrency() int {
	n := runtime.GOMAXPROCS(0) * 2
	if n < 4 {
		n = 4
	}
	if n > 16 {
		n = 16
	}
	return n
}

// ResolveConcurrency returns requested if positive, otherwise DefaultConcurrency().
func ResolveConcurrency(requested int) int {
	if requested > 0 {
		return requested
	}
	return DefaultConcurrency()
}

// MaxParallelWorkers returns the default bounded worker count.
func MaxParallelWorkers() int {
	return DefaultConcurrency()
}

// RunJobs executes jobs using at most maxWorkers concurrent goroutines.
func RunJobs[T any](jobs []func() T, maxWorkers int, onPanic func(any)) []T {
	return RunJobsContext(context.Background(), jobs, maxWorkers, onPanic)
}

// RunJobsContext executes jobs using a flat bounded semaphore of maxWorkers goroutines,
// stopping dispatch immediately if ctx is canceled.
func RunJobsContext[T any](ctx context.Context, jobs []func() T, maxWorkers int, onPanic func(any)) []T {
	if len(jobs) == 0 {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if maxWorkers < 1 {
		maxWorkers = 1
	}

	results := make([]T, len(jobs))
	workers := make(chan struct{}, maxWorkers)
	var wg sync.WaitGroup

dispatchLoop:
	for i, job := range jobs {
		select {
		case <-ctx.Done():
			break dispatchLoop
		case workers <- struct{}{}:
		}

		// Re-check after acquiring a worker slot to avoid spawning work on an already canceled context.
		if ctx.Err() != nil {
			<-workers
			break dispatchLoop
		}

		wg.Add(1)
		go func(index int, jobFn func() T) {
			defer wg.Done()
			defer func() {
				<-workers
			}()
			defer func() {
				if recovered := recover(); recovered != nil {
					if onPanic != nil {
						onPanic(recovered)
					}
				}
			}()

			results[index] = jobFn()
		}(i, job)
	}

	wg.Wait()
	return results
}
