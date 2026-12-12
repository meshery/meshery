package dataloader

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/meshery/meshery/server/internal/graphql/model"
	"github.com/meshery/meshery/server/models"
)

// DataPlaneBatchLoader batches and caches data-plane lookups per cluster for a single request.
type DataPlaneBatchLoader struct {
	ctx            context.Context
	providerGetter func(ctx context.Context) models.GenericPersisterGetter
	mu             sync.Mutex
	cache          map[string]*model.DataPlaneClusterResult
	inFlight       map[string][]chan dataPlaneBatchResult
	queue          map[string][]chan dataPlaneBatchResult
	timer          *time.Timer
	batchWait      time.Duration
}

type dataPlaneBatchResult struct {
	res *model.DataPlaneClusterResult
	err error
}

// newDataPlaneBatchLoader constructs a new loader instance scoped to the request context.
func newDataPlaneBatchLoader(ctx context.Context, providerGetter func(ctx context.Context) models.GenericPersisterGetter) *DataPlaneBatchLoader {
	if ctx == nil {
		ctx = context.Background()
	}
	return &DataPlaneBatchLoader{
		ctx:            ctx,
		providerGetter: providerGetter,
		cache:          make(map[string]*model.DataPlaneClusterResult),
		inFlight:       make(map[string][]chan dataPlaneBatchResult),
		queue:          make(map[string][]chan dataPlaneBatchResult),
		batchWait:      2 * time.Millisecond,
	}
}

// Load loads data planes for a single cluster ID, batching concurrent requests within the batch window.
// Internally it fetches and caches all mesh types per cluster, and filters the returned slice to the
// requested selectors (or returns all cached mesh types if selectors is empty).
func (l *DataPlaneBatchLoader) Load(clusterID string, selectors []model.MeshType) ([]*model.DataPlane, error) {
	if clusterID == "" {
		return nil, nil
	}
	res, err := l.LoadMany([]string{clusterID}, selectors)
	if err != nil {
		return nil, err
	}
	return res[clusterID], nil
}

func filterDataPlanesBySelectors(clusterRes *model.DataPlaneClusterResult, selectors []model.MeshType) ([]*model.DataPlane, error) {
	if clusterRes == nil {
		return nil, nil
	}
	if len(selectors) == 0 {
		for _, s := range model.AllMeshType {
			if err, ok := clusterRes.SelectorErrors[s]; ok {
				return nil, err
			}
		}
		return slices.Clone(clusterRes.Data), nil
	}
	byName := make(map[string]*model.DataPlane, len(clusterRes.Data))
	for _, dp := range clusterRes.Data {
		if dp != nil {
			byName[dp.Name] = dp
		}
	}
	seen := make(map[string]struct{}, len(selectors))
	filtered := make([]*model.DataPlane, 0, len(selectors))
	for _, s := range selectors {
		name := strings.ToLower(s.String())
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		if err, ok := clusterRes.SelectorErrors[s]; ok {
			return nil, err
		}
		if dp, ok := byName[name]; ok {
			filtered = append(filtered, dp)
		}
	}
	return filtered, nil
}

// LoadMany loads data planes for multiple cluster IDs, leveraging batching, in-flight coalescing,
// and in-memory cache. All uncached, non-in-flight cluster IDs are enqueued atomically under a single
// lock before the batch timer fires, guaranteeing one SQL batch without goroutine scheduling races.
func (l *DataPlaneBatchLoader) LoadMany(clusterIDs []string, selectors []model.MeshType) (map[string][]*model.DataPlane, error) {
	if len(clusterIDs) == 0 {
		return make(map[string][]*model.DataPlane), nil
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
		return make(map[string][]*model.DataPlane), nil
	}

	resultMap := make(map[string][]*model.DataPlane, len(uniq))
	pending := make(map[string]chan dataPlaneBatchResult)

	l.mu.Lock()
	queuedNew := false
	for _, cid := range uniq {
		if cached, ok := l.cache[cid]; ok {
			dps, err := filterDataPlanesBySelectors(cached, selectors)
			if err != nil {
				l.mu.Unlock()
				return nil, err
			}
			resultMap[cid] = dps
			continue
		}
		ch := make(chan dataPlaneBatchResult, 1)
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
			dps, err := filterDataPlanesBySelectors(res.res, selectors)
			if err != nil {
				return nil, err
			}
			resultMap[cid] = dps
		case <-l.ctx.Done():
			return nil, l.ctx.Err()
		}
	}

	return resultMap, nil
}

// dispatch processes all queued cluster IDs by executing a single batched query for all mesh types.
func (l *DataPlaneBatchLoader) dispatch() {
	l.mu.Lock()
	queue := l.queue
	l.queue = make(map[string][]chan dataPlaneBatchResult)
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

	var resultsByCluster map[string]*model.DataPlaneClusterResult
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
		var res dataPlaneBatchResult
		if err != nil {
			res = dataPlaneBatchResult{err: err}
		} else {
			clusterRes := resultsByCluster[cid]
			l.cache[cid] = clusterRes
			res = dataPlaneBatchResult{res: clusterRes}
		}
		for _, ch := range waiters {
			ch <- res
		}
	}
}

// safeBatch wraps provider resolution and BatchGetDataPlaneStateDetailed with panic recovery
// to protect the timer goroutine and prevent stranding waiting callers.
func (l *DataPlaneBatchLoader) safeBatch(selectors []model.MeshType, clusterIDs []string) (res map[string]*model.DataPlaneClusterResult, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("data plane batch loader panic: %v", r)
		}
	}()
	var provider models.GenericPersisterGetter
	if l.providerGetter != nil {
		provider = l.providerGetter(l.ctx)
	}
	return model.BatchGetDataPlaneStateDetailed(l.ctx, selectors, provider, clusterIDs)
}
