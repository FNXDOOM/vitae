package jobs

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/jobsearch"
	"github.com/FNXDOOM/vitae/backend/internal/store"
)

type PortalClient interface {
	Portal() string
	SearchPage(context.Context, jobsearch.Query, int) (jobsearch.Page, error)
}

type PortalWorker struct {
	store   *store.Store
	client  PortalClient
	wake    chan struct{}
	begin   sync.Mutex
	started bool
	ctx     context.Context
	cancel  context.CancelFunc
	done    chan struct{}
}

func NewPortalWorker(db *store.Store, client PortalClient) (*PortalWorker, error) {
	if db == nil || client == nil || client.Portal() != jobsearch.Freehire {
		return nil, fmt.Errorf("%w: reviewed portal required", store.ErrValidation)
	}
	return &PortalWorker{store: db, client: client, wake: make(chan struct{}, 1)}, nil
}
func (w *PortalWorker) SupportsPortalSearch() bool { return w != nil && w.client != nil }
func (w *PortalWorker) Running() bool {
	if w == nil {
		return false
	}
	w.begin.Lock()
	defer w.begin.Unlock()
	return w.started && w.ctx.Err() == nil
}
func (w *PortalWorker) Wake() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}
func (w *PortalWorker) Start(parent context.Context, pages bool) error {
	return w.StartWhenReady(parent, pages, nil)
}

func (w *PortalWorker) StartWhenReady(parent context.Context, pages bool, ready <-chan struct{}) error {
	if parent == nil {
		return store.ErrValidation
	}
	w.begin.Lock()
	defer w.begin.Unlock()
	if w.started {
		return fmt.Errorf("portal worker already started")
	}
	parent, release, err := w.store.AcquireWorkerLease(parent, "portal")
	if err != nil {
		return err
	}
	if err := w.store.RecoverPortalQueue(parent, pages); err != nil {
		release()
		return err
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
		w.loop(pages)
	}()
	return nil
}
func (w *PortalWorker) Stop(ctx context.Context) error {
	w.begin.Lock()
	if !w.started {
		w.begin.Unlock()
		return nil
	}
	cancel, done := w.cancel, w.done
	w.begin.Unlock()
	cancel()
	select {
	case <-done:
		w.begin.Lock()
		if w.done == done {
			w.started = false
		}
		w.begin.Unlock()
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (w *PortalWorker) loop(pages bool) {
	for {
		select {
		case <-w.wake:
		case <-time.After(time.Second):
		case <-w.ctx.Done():
			return
		}
		for {
			ids, err := w.store.PortalQueue(w.ctx, 1, pages)
			if err != nil || len(ids) == 0 {
				break
			}
			if err := w.Process(w.ctx, ids[0]); err != nil {
				break
			}
			select {
			case <-w.ctx.Done():
				return
			default:
			}
		}
	}
}

// Process executes one ordinary mobile search outside the initiating HTTP
// context. Partial findings are safe to reconcile on an explicit retry.
func (w *PortalWorker) Process(ctx context.Context, jobID string) error {
	execution, claimed, err := w.store.ClaimPortalSearch(ctx, jobID)
	if err != nil {
		return err
	}
	if !claimed {
		return nil
	}
	page, err := w.client.SearchPage(ctx, execution.Query, execution.Offset)
	if err == nil && ctx.Err() == nil {
		_, saveErr := w.store.CompletePortalSearch(ctx, execution, page)
		if saveErr == nil {
			return nil
		}
		err = saveErr
	}
	if err == nil {
		err = ctx.Err()
	}
	stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if stopErr := w.store.FailPortalSearch(stopCtx, execution, err); stopErr != nil {
		return stopErr
	}
	return err
}
