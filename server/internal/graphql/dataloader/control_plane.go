package dataloader

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/meshery/meshery/server/internal/graphql/model"
	"github.com/meshery/meshery/server/models"
)

// ControlPlaneBatchLoader batches and caches control plane lookups per cluster for a single request.
type ControlPlaneBatchLoader struct {
	ctx            context.Context
	providerGetter func(ctx context.Context) models.GenericPersisterGetter
	mu             sync.Mutex
	cache          map[string][]*model.ControlPlane
	inFlight       map[string][]chan batchResult
	queue          map[string][]chan batchResult
	timer          *time.Timer
	batchWait      time.Duration
	beforeDispatch func()
}

type batchResult struct {
	data []*model.ControlPlane
	err  error
}

// newControlPlaneBatchLoader constructs a new loader instance scoped to the request context.
func newControlPlaneBatchLoader(ctx context.Context, providerGetter func(ctx context.Context) models.GenericPersisterGetter) *ControlPlaneBatchLoader {
	if ctx == nil {
		ctx = context.Background()
	}
	return &ControlPlaneBatchLoader{
		ctx:            ctx,
		providerGetter: providerGetter,
		cache:          make(map[string][]*model.ControlPlane),
		inFlight:       make(map[string][]chan batchResult),
		queue:          make(map[string][]chan batchResult),
		batchWait:      2 * time.Millisecond,
	}
}

// Load loads control planes for a single cluster ID, batching concurrent requests within the batch window.
func (l *ControlPlaneBatchLoader) Load(clusterID string, selectors []model.MeshType) ([]*model.ControlPlane, error) {
	if clusterID == "" {
		return nil, nil
	}
	res, err := l.LoadMany([]string{clusterID}, selectors)
	if err != nil {
		return nil, err
	}
	return res[clusterID], nil
}

// LoadMany loads control planes for multiple cluster IDs, leveraging batching, in-memory cache,
// and atomic enqueueing under a single lock. Like Load, it ignores selectors and returns all mesh
// types for each cluster (leaving selector filtering to the resolver), unlike DataPlaneBatchLoader.LoadMany
// which filters internally.
func (l *ControlPlaneBatchLoader) LoadMany(clusterIDs []string, selectors []model.MeshType) (map[string][]*model.ControlPlane, error) {
	if len(clusterIDs) == 0 {
		return make(map[string][]*model.ControlPlane), nil
	}
	if err := l.ctx.Err(); err != nil {
		return nil, err
	}

	seen := make(map[string]struct{}, len(clusterIDs))
	uniq := make([]string, 0, len(clusterIDs))
	for _, cid := range clusterIDs {
		if cid == "" {
			continue
		}
		if _, ok := seen[cid]; !ok {
			seen[cid] = struct{}{}
			uniq = append(uniq, cid)
		}
	}
	if len(uniq) == 0 {
		return make(map[string][]*model.ControlPlane), nil
	}

	resultMap := make(map[string][]*model.ControlPlane, len(uniq))
	pending := make(map[string]chan batchResult)

	l.mu.Lock()
	queuedNew := false
	for _, cid := range uniq {
		if cached, ok := l.cache[cid]; ok {
			resultMap[cid] = slices.Clone(cached)
			continue
		}
		ch := make(chan batchResult, 1)
		if _, inFlight := l.inFlight[cid]; inFlight {
			l.inFlight[cid] = append(l.inFlight[cid], ch)
		} else {
			l.queue[cid] = append(l.queue[cid], ch)
			queuedNew = true
		}
		pending[cid] = ch
	}
	if queuedNew && l.timer == nil {
		l.timer = time.AfterFunc(l.batchWait, func() {
			l.dispatch()
		})
	}
	l.mu.Unlock()

	for cid, ch := range pending {
		select {
		case res := <-ch:
			if ctxErr := l.ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
			if res.err != nil {
				return nil, res.err
			}
			resultMap[cid] = slices.Clone(res.data)
		case <-l.ctx.Done():
			return nil, l.ctx.Err()
		}
	}

	return resultMap, nil
}

// dispatch processes all queued cluster IDs by executing a batched query for all mesh types.
func (l *ControlPlaneBatchLoader) dispatch() {
	l.mu.Lock()
	before := l.beforeDispatch
	l.mu.Unlock()
	if before != nil {
		before()
	}

	l.mu.Lock()
	queue := l.queue
	l.queue = make(map[string][]chan batchResult)
	l.timer = nil
	if len(queue) == 0 {
		l.mu.Unlock()
		return
	}
	clusterIDs := make([]string, 0, len(queue))
	for cid, chans := range queue {
		l.inFlight[cid] = append(l.inFlight[cid], chans...)
		clusterIDs = append(clusterIDs, cid)
	}
	l.mu.Unlock()

	var resultsByCluster map[string]*model.ControlPlaneClusterResult
	var err error
	if ctxErr := l.ctx.Err(); ctxErr != nil {
		err = ctxErr
	} else {
		// Always load every mesh type so concurrent callers with different selectors
		// in the same batch window never poison the per-cluster cache.
		resultsByCluster, err = l.safeBatch(model.AllMeshType, clusterIDs)
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	for _, cid := range clusterIDs {
		waiters := l.inFlight[cid]
		delete(l.inFlight, cid)
		var res batchResult
		if err != nil {
			res = batchResult{err: err}
		} else if clusterRes := resultsByCluster[cid]; clusterRes != nil && clusterRes.Err != nil {
			// Keep Pod decode errors scoped to the affected cluster without caching the error.
			res = batchResult{err: clusterRes.Err}
		} else {
			var data []*model.ControlPlane
			if clusterRes != nil {
				data = clusterRes.Data
			}
			l.cache[cid] = data
			res = batchResult{data: data}
		}
		for _, ch := range waiters {
			ch <- res
		}
	}
}

// safeBatch wraps provider resolution and BatchGetControlPlaneStateDetailed with panic recovery
// to protect the timer goroutine.
func (l *ControlPlaneBatchLoader) safeBatch(selectors []model.MeshType, clusterIDs []string) (res map[string]*model.ControlPlaneClusterResult, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("control plane batch loader panic: %v", r)
		}
	}()
	var provider models.GenericPersisterGetter
	if l.providerGetter != nil {
		provider = l.providerGetter(l.ctx)
	}
	return model.BatchGetControlPlaneStateDetailed(l.ctx, selectors, provider, clusterIDs)
}
