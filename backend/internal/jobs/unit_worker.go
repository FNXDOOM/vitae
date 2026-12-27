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

// UnitWorker owns only registered Go unit jobs. API request contexts are never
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

// Start is used only with the legacy runner absent. A second worker cannot
// adopt old jobs and their process-ambiguous provider outcomes.
func (w *UnitWorker) Start(parent context.Context) error {
	if parent == nil {
		return fmt.Errorf("%w: worker context is required", store.ErrValidation)
	}
	w.begin.Lock()
	defer w.begin.Unlock()
	if w.started {
		return fmt.Errorf("unit worker already started")
	}
	if err := w.store.RecoverGoUnits(parent, time.Now().UTC()); err != nil {
		return fmt.Errorf("recover unit jobs: %w", err)
	}
	if w.score != nil {
		if err := w.store.RecoverMobileScores(parent, time.Now().UTC()); err != nil {
			return fmt.Errorf("recover mobile scores: %w", err)
		}
	}
	if w.translator != nil {
		if err := w.store.RecoverProfileTranslations(parent, time.Now().UTC()); err != nil {
			return err
		}
	}
	w.ctx, w.cancel = context.WithCancel(parent)
	w.done = make(chan struct{})
	w.started = true
	go w.loop()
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
		w.started = false
		w.cancel, w.done = nil, make(chan struct{})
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

func (w *UnitWorker) loop() {
	defer close(w.done)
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
		ids, err := func() ([]string, error) {
			remaining := w.limit - len(running)
			if remaining <= 0 {
				return nil, nil
			}
			pending, err := w.store.QueuedUnitIDs(w.ctx, remaining)
			if err != nil {
				return nil, err
			}
			if w.document != nil && len(pending) < remaining {
				extra, err := w.store.QueuedDocumentIDs(w.ctx, remaining-len(pending))
				if err != nil {
					return nil, err
				}
				pending = append(pending, extra...)
			}
			if w.score != nil && len(pending) < remaining {
				extra, err := w.store.QueuedMobileScoreIDs(w.ctx, remaining-len(pending))
				if err != nil {
					return nil, err
				}
				pending = append(pending, extra...)
			}
			if w.translator != nil && len(pending) < remaining {
				extra, err := w.store.QueuedProfileTranslationIDs(w.ctx, remaining-len(pending))
				if err != nil {
					return nil, err
				}
				pending = append(pending, extra...)
			}
			return pending, nil
		}()
		if err != nil && w.ctx.Err() == nil {
			log.Printf("standalone unit queue unavailable")
		}
		if err == nil {
			for _, id := range ids {
				running[id] = struct{}{}
				go func(jobID string) {
					var result error
					if jobType, _ := w.store.JobType(w.ctx, jobID); jobType == "write-document" || jobType == "refine" {
						result = w.ProcessDocument(w.ctx, jobID)
					} else if jobType == "mobile-position-score" {
						result = w.ProcessMobileScore(w.ctx, jobID)
					} else if jobType == "" && w.translator != nil {
						result = w.ProcessProfileTranslation(w.ctx, jobID)
					} else {
						result = w.Process(w.ctx, jobID)
					}
					results <- unitResult{job: jobID, err: result}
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

// Process executes exactly one claim. No raw provider answer or error is
// written to the Job record by this function.
func (w *UnitWorker) Process(ctx context.Context, job string) error {
	if ctx == nil {
		return store.ErrValidation
	}
	execution, claimed, err := w.store.ClaimUnit(ctx, job, time.Now().UTC())
	if err != nil || !claimed {
		return err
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
	stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, stopErr := w.store.StopUnit(stopCtx, execution.Scope.JobID, "RUNNING", time.Now().UTC())
	if stopErr != nil {
		return errors.Join(generateErr, stopErr)
	}
	return generateErr
}
