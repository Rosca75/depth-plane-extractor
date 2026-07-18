// parallel.go — one tiny helper to spread row/column loops across CPU cores.
//
// Almost every hot loop in this app walks millions of independent pixels
// (blur passes, composites, mask builds). Splitting those loops into one
// chunk per core is the cheapest optimisation available — pure stdlib, no
// locking, no shared writes (each chunk owns a disjoint slice of the output).
package main

import (
	"runtime"
	"sync"
)

// parallelFor runs body(start, end) over [0, n) split into roughly equal
// chunks, one goroutine per CPU core, and waits for all of them. body MUST
// only write to indices within its own [start, end) range. For tiny n the
// slicing overhead is negligible (a handful of goroutines), so callers don't
// need a sequential fallback.
func parallelFor(n int, body func(start, end int)) {
	if n <= 0 {
		return
	}
	workers := runtime.NumCPU()
	if workers > n {
		workers = n
	}
	if workers <= 1 {
		body(0, n)
		return
	}
	chunk := (n + workers - 1) / workers
	var wg sync.WaitGroup
	for start := 0; start < n; start += chunk {
		end := start + chunk
		if end > n {
			end = n
		}
		wg.Add(1)
		go func(s, e int) {
			defer wg.Done()
			body(s, e)
		}(start, end)
	}
	wg.Wait()
}
