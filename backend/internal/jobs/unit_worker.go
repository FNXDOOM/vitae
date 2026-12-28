package jobs

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/store"
)

type BeforeProvider func(context.Context) error
type BeforeDocumentProvider func(context.Context, store.DocumentExecution) error
type UnitGenerator func(context.Context, store.UnitExecution, BeforeProvider) (store.UnitAnswer, error)
type DocumentGenerator func(context.Context, store.DocumentExecution, BeforeDocumentProvider) (store.DocumentAnswer, error)
type ProfileTranslator func(context.Context, store.TranslationExecution, BeforeProvider) (store.TranslatableProfile, error)
type ScoreGenerator func(context.Context, store.MobileScoreExecution, BeforeProvider) (store.ScoreAnswer, error)

// UnitWorker owns only explicitly enabled Go jobs. API request contexts are never
// propagated into background execution or cancellation classification.
type UnitWorker struct {
	store      *store.Store
	generate   UnitGenerator
	document   DocumentGenerator
	translator ProfileTranslator
	score      ScoreGenerator
	limit      int
	interval   time.Duration
	wake       chan struct{}

	begin   sync.Mutex
	started bool
	ctx     context.Context
	cancel  context.CancelFunc
	done    chan struct{}
}

func NewUnitWorker(db *store.Store, generator UnitGenerator, concurrency int, interval time.Duration) (*UnitWorker, error) {
	if db == nil || generator == nil {
		return nil, fmt.Errorf("%w: real store and provider dispatcher are required", store.ErrValidation)
	}
	if concurrency < 1 || concurrency > 3 {
		return nil, fmt.Errorf("%w: worker concurrency must be between one and three", store.ErrValidation)
	}
	if interval <= 0 {
		interval = time.Second
	}
	return &UnitWorker{store: db, generate: generator, limit: concurrency, interval: interval, wake: make(chan struct{}, 1)}, nil
}

func (w *UnitWorker) SupportsProfileTranslation() bool {
	w.begin.Lock()
	defer w.begin.Unlock()
	return w.translator != nil
}

func (w *UnitWorker) Running() bool {
	if w == nil {
		return false
	}
	w.begin.Lock()
	defer w.begin.Unlock()
	return w.started && w.ctx.Err() == nil
}

func (w *UnitWorker) SupportsMobileScoring() bool {
	w.begin.Lock()
	defer w.begin.Unlock()
	return w.score != nil
}

// EnableMobileScoring registers only the reviewed mobile-position-score path.
func (w *UnitWorker) EnableMobileScoring(generator ScoreGenerator) error {
	if generator == nil {
		return fmt.Errorf("%w: real score generator required", store.ErrValidation)
	}
	w.begin.Lock()
	defer w.begin.Unlock()
	if w.started {
		return fmt.Errorf("score generator cannot be added to a running worker")
	}
	w.score = generator
	return nil
}

// EnableDocumentGeneration keeps one shared worker and bound for both kinds.
func (w *UnitWorker) EnableDocumentGeneration(generator DocumentGenerator) error {
	if generator == nil {
		return fmt.Errorf("%w: document task implementation required", store.ErrValidation)
	}
	w.begin.Lock()
	defer w.begin.Unlock()
	if w.started {
		return fmt.Errorf("document worker already started")
	}
	w.document = generator
	return nil
}

func (w *UnitWorker) EnableProfileTranslation(translator ProfileTranslator) error {
	if translator == nil {
		return fmt.Errorf("%w: real profile translator required", store.ErrValidation)
	}
	w.begin.Lock()
	defer w.begin.Unlock()
	if w.started {
		return fmt.Errorf("profile translator cannot be added to a running worker")
	}
	w.translator = translator
	return nil
}

type EnabledQueues struct {
	Units, Documents, Translations, Scores bool
}

// Start limits both recovery and dispatch to the explicitly enabled queues.
func (w *UnitWorker) Start(parent context.Context, enabled EnabledQueues) error {
	return w.StartWhenReady(parent, enabled, nil)
}

// StartWhenReady acquires the lease and recovers interrupted work, but leaves
// queued jobs untouched until every configured worker has started.
func (w *UnitWorker) StartWhenReady(parent context.Context, enabled EnabledQueues, ready <-chan struct{}) error {
	if parent == nil {
		return fmt.Errorf("%w: worker context is required", store.ErrValidation)
	}
	w.begin.Lock()
	defer w.begin.Unlock()
	if w.started {
		return fmt.Errorf("unit worker already started")
	}
	if enabled == (EnabledQueues{}) || enabled.Documents && w.document == nil ||
		enabled.Translations && w.translator == nil || enabled.Scores && w.score == nil {
		return fmt.Errorf("%w: missing configured dispatcher", store.ErrValidation)
	}
	parent, release, err := w.store.AcquireWorkerLease(parent, "ai")
	if err != nil {
		return err
	}
	defer func() {
		if !w.started {
			release()
		}
	}()
	if enabled.Units || enabled.Documents {
		if err := w.store.RecoverGoJobs(parent, time.Now().UTC(), enabled.Units, enabled.Documents); err != nil {
			return fmt.Errorf("recover document jobs: %w", err)
		}
	}
	if enabled.Scores {
		if err := w.store.RecoverMobileScores(parent, time.Now().UTC()); err != nil {
			return fmt.Errorf("recover mobile scores: %w", err)
		}
	}
	if enabled.Translations {
		if err := w.store.RecoverProfileTranslations(parent, time.Now().UTC()); err != nil {
			return err
		}
	}
	w.ctx, w.cancel = context.WithCancel(parent)
	w.done = make(chan struct{})
	w.started = true
	go func() {
		defer close(w.done)
		defer release()
		if ready != nil {
			select {
			case <-ready:
			case <-w.ctx.Done():
				return
			}
		}
		w.loop(enabled)
	}()
	return nil
}

func (w *UnitWorker) Wake() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (w *UnitWorker) Stop(ctx context.Context) error {
	w.begin.Lock()
	if !w.started {
		w.begin.Unlock()
		return nil
	}
	cancel, done := w.cancel, w.done
	w.begin.Unlock()
	cancel()
	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	select {
	case <-done:
		w.begin.Lock()
		if w.done == done {
			w.started = false
			w.cancel, w.done = nil, nil
		}
		w.begin.Unlock()
		return nil
	case <-timer.C:
		return fmt.Errorf("stop unit worker: deadline exceeded")
	case <-ctx.Done():
		return ctx.Err()
	}
}

type unitResult struct {
	job string
	err error
}

func (w *UnitWorker) loop(enabled EnabledQueues) {
	type queue struct {
		list    func(context.Context, int) ([]string, error)
		process func(context.Context, string) error
	}
	var queues []queue
	if enabled.Units {
		queues = append(queues, queue{w.store.QueuedUnitIDs, w.Process})
	}
	if enabled.Documents {
		queues = append(queues, queue{w.store.QueuedDocumentIDs, w.ProcessDocument})
	}
	if enabled.Scores {
		queues = append(queues, queue{w.store.QueuedMobileScoreIDs, w.ProcessMobileScore})
	}
	if enabled.Translations {
		queues = append(queues, queue{w.store.QueuedProfileTranslationIDs, w.ProcessProfileTranslation})
	}
	next := 0
	running := make(map[string]struct{})
	results := make(chan unitResult, w.limit)
	defer func() {
		for len(running) > 0 {
			result := <-results
			delete(running, result.job)
		}
	}()
	// Receive completed work before each poll to prevent a busy queue from
	// starving completion cleanup.
	collect := func() {
		for {
			select {
			case result := <-results:
				delete(running, result.job)
				if result.err != nil {
					log.Printf("unit execution stopped")
				}
			default:
				return
			}
		}
	}
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		if w.ctx.Err() != nil {
			return
		}
		collect()
		// Rotate even at concurrency one. Each list query already restricts
		// the job type and each claim independently validates ownership.
		for i := 0; i < len(queues) && len(running) < w.limit; i++ {
			q := queues[next]
			next = (next + 1) % len(queues)
			ids, err := q.list(w.ctx, w.limit-len(running))
			if err != nil {
				if w.ctx.Err() == nil {
					log.Printf("standalone queue unavailable")
				}
				continue
			}
			for _, id := range ids {
				if _, active := running[id]; active {
					continue
				}
				running[id] = struct{}{}
				go func(jobID string) {
					results <- unitResult{job: jobID, err: q.process(w.ctx, jobID)}
				}(id)
			}
		}
		timer.Reset(w.interval)
		select {
		case <-w.ctx.Done():
			return
		case result := <-results:
			delete(running, result.job)
			if result.err != nil {
				log.Printf("unit execution stopped")
				// Avoid repeatedly spinning on a persistent claim error.
				select {
				case <-w.ctx.Done():
					return
				case <-timer.C:
					continue
				case <-w.wake:
				}
			}
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		case <-w.wake:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		case <-timer.C:
		}
	}
}

// A failed claim rolls back to QUEUED. Retire only permanent input failures
// before dispatch, or the same oldest row will consume every free slot.
// Keep the lease and cancellation on this write; leave transient failures queued.
func (w *UnitWorker) rejectInvalidRewrite(ctx context.Context, job string, err error) error {
	if !errors.Is(err, store.ErrLegacyExecution) && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	_, stopErr := w.store.StopGoJob(ctx, job, "QUEUED", time.Now().UTC())
	return errors.Join(err, stopErr)
}

// Process executes exactly one claim. No raw provider answer or error is
// written to the Job record by this function.
func (w *UnitWorker) Process(ctx context.Context, job string) error {
	if ctx == nil {
		return store.ErrValidation
	}
	execution, claimed, err := w.store.ClaimUnit(ctx, job, time.Now().UTC())
	if err != nil || !claimed {
		return w.rejectInvalidRewrite(ctx, job, err)
	}
	var generateErr error
	if execution.Changed {
		_, generateErr = w.store.CompleteUnit(ctx, execution, store.UnitAnswer{}, time.Now().UTC())
	} else {
		answer, err := w.generate(ctx, execution, func(reservation context.Context) error {
			if err := w.store.ReserveUnitProvider(reservation, execution, time.Now().UTC()); err != nil {
				return err
			}
			execution.ProviderStarted = true
			return nil
		})
		if err == nil {
			_, generateErr = w.store.CompleteUnit(ctx, execution, answer, time.Now().UTC())
		} else {
			generateErr = err
		}
	}
	if generateErr == nil {
		return nil
	}
	// Independent cancellation/time budget: an expired provider request must
	// still record the terminal attempt outcome.
	stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, stopErr := w.store.StopUnit(stopCtx, execution.Scope.JobID, "RUNNING", time.Now().UTC())
	if stopErr != nil {
		return errors.Join(generateErr, stopErr)
	}
	return generateErr
}
