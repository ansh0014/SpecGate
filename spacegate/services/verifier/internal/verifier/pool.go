package verifier

import (
	"context"
	"net/http"
	"runtime"
	"sync"

	"github.com/specgate/specgate/shared/go/types"
)

const defaultQueueSize = 64

type verifyResult struct {
	scorecard types.Scorecard
	err       error
}

type verifyJob struct {
	ctx     context.Context
	request types.VerifyRequest
	result  chan verifyResult
}

// Pool bounds concurrent verification work using a fixed number of workers
// reading from a bounded job channel.
type Pool struct {
	jobs   chan verifyJob
	wg     sync.WaitGroup
	mu     sync.RWMutex
	closed bool
}

func NewPool(workerCount, queueSize int) *Pool {
	if workerCount < 1 {
		workerCount = runtime.GOMAXPROCS(0)
	}
	if queueSize < 1 {
		queueSize = defaultQueueSize
	}

	pool := &Pool{
		jobs: make(chan verifyJob, queueSize),
	}
	pool.wg.Add(workerCount)
	for i := 0; i < workerCount; i++ {
		go pool.runWorker()
	}
	return pool
}

func (p *Pool) runWorker() {
	defer p.wg.Done()
	for job := range p.jobs {
		if err := job.ctx.Err(); err != nil {
			job.result <- verifyResult{err: err}
			continue
		}
		card, err := Verify(job.ctx, job.request)
		job.result <- verifyResult{scorecard: card, err: err}
	}
}

// Submit enqueues a verification request or fails fast with 503 RESOURCE_EXHAUSTED
// when the bounded queue is full or the pool is shutting down.
func (p *Pool) Submit(ctx context.Context, request types.VerifyRequest) (types.Scorecard, error) {
	if err := ctx.Err(); err != nil {
		return types.Scorecard{}, err
	}

	job := verifyJob{
		ctx:     ctx,
		request: request,
		result:  make(chan verifyResult, 1),
	}

	p.mu.RLock()
	if p.closed {
		p.mu.RUnlock()
		return types.Scorecard{}, types.APIError{
			Code:    "UPSTREAM_UNAVAILABLE",
			Message: "verifier pool is shutting down",
			Status:  http.StatusServiceUnavailable,
		}
	}

	select {
	case p.jobs <- job:
		p.mu.RUnlock()
	case <-ctx.Done():
		p.mu.RUnlock()
		return types.Scorecard{}, ctx.Err()
	default:
		p.mu.RUnlock()
		return types.Scorecard{}, types.APIError{
			Code:    "RESOURCE_EXHAUSTED",
			Message: "verifier worker queue is full; retry later",
			Status:  http.StatusServiceUnavailable,
		}
	}

	select {
	case outcome := <-job.result:
		return outcome.scorecard, outcome.err
	case <-ctx.Done():
		return types.Scorecard{}, ctx.Err()
	}
}

// Shutdown stops accepting new jobs and waits for all active workers to finish.
func (p *Pool) Shutdown() {
	p.mu.Lock()
	if !p.closed {
		p.closed = true
		close(p.jobs)
	}
	p.mu.Unlock()
	p.wg.Wait()
}
