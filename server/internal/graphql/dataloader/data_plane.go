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
	cache          map[string][]*model.DataPlane
	queue          map[string][]chan dataPlaneBatchResult
	timer          *time.Timer
	batchWait      time.Duration
}

type dataPlaneBatchResult struct {
	data []*model.DataPlane
	err  error
}

// newDataPlaneBatchLoader constructs a new loader instance scoped to the request context.
func newDataPlaneBatchLoader(ctx context.Context, providerGetter func(ctx context.Context) models.GenericPersisterGetter) *DataPlaneBatchLoader {
	if ctx == nil {
		ctx = context.Background()
	}
	return &DataPlaneBatchLoader{
		ctx:            ctx,
		providerGetter: providerGetter,
		cache:          make(map[string][]*model.DataPlane),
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
	if err := l.ctx.Err(); err != nil {
		return nil, err
	}

	l.mu.Lock()
	if cached, ok := l.cache[clusterID]; ok {
		l.mu.Unlock()
		return filterDataPlanesBySelectors(cached, selectors), nil
	}

	resultChan := make(chan dataPlaneBatchResult, 1)
	l.queue[clusterID] = append(l.queue[clusterID], resultChan)

	if l.timer == nil {
		l.timer = time.AfterFunc(l.batchWait, func() {
			l.dispatch()
		})
	}
	l.mu.Unlock()

	select {
	case res := <-resultChan:
		if res.err != nil {
			return nil, res.err
		}
		return filterDataPlanesBySelectors(res.data, selectors), nil
	case <-l.ctx.Done():
		return nil, l.ctx.Err()
	}
}

func filterDataPlanesBySelectors(all []*model.DataPlane, selectors []model.MeshType) []*model.DataPlane {
	if len(selectors) == 0 {
		return slices.Clone(all)
	}
	byName := make(map[string]*model.DataPlane, len(all))
	for _, dp := range all {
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
		if dp, ok := byName[name]; ok {
			filtered = append(filtered, dp)
		}
	}
	return filtered
}

// LoadMany loads data planes for multiple cluster IDs, leveraging batching and in-memory cache.
// All uncached cluster IDs are enqueued atomically under a single lock before the batch timer fires,
// guaranteeing they are dispatched in one SQL batch without goroutine scheduling races.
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
	for _, cid := range uniq {
		if cached, ok := l.cache[cid]; ok {
			resultMap[cid] = filterDataPlanesBySelectors(cached, selectors)
			continue
		}
		ch := make(chan dataPlaneBatchResult, 1)
		l.queue[cid] = append(l.queue[cid], ch)
		pending[cid] = ch
	}
	if len(pending) > 0 && l.timer == nil {
		l.timer = time.AfterFunc(l.batchWait, func() {
			l.dispatch()
		})
	}
	l.mu.Unlock()

	for cid, ch := range pending {
		select {
		case res := <-ch:
			if res.err != nil {
				return nil, res.err
			}
			resultMap[cid] = filterDataPlanesBySelectors(res.data, selectors)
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
	l.mu.Unlock()

	if len(queue) == 0 {
		return
	}

	clusterIDs := make([]string, 0, len(queue))
	for cid := range queue {
		clusterIDs = append(clusterIDs, cid)
	}

	var resultsByCluster map[string][]*model.DataPlane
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

	for cid, chans := range queue {
		var res dataPlaneBatchResult
		if err != nil {
			res = dataPlaneBatchResult{err: err}
		} else {
			data := resultsByCluster[cid]
			l.cache[cid] = data
			res = dataPlaneBatchResult{data: slices.Clone(data)}
		}
		for _, ch := range chans {
			ch <- res
		}
	}
}

// safeBatch wraps provider resolution and BatchGetDataPlaneState with panic recovery
// to protect the timer goroutine and prevent stranding waiting callers.
func (l *DataPlaneBatchLoader) safeBatch(selectors []model.MeshType, clusterIDs []string) (res map[string][]*model.DataPlane, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("data plane batch loader panic: %v", r)
		}
	}()
	var provider models.GenericPersisterGetter
	if l.providerGetter != nil {
		provider = l.providerGetter(l.ctx)
	}
	return model.BatchGetDataPlaneState(l.ctx, selectors, provider, clusterIDs)
}
