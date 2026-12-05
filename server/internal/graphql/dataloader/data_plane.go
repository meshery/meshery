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
		return slices.Clone(cached), nil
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
		return res.data, res.err
	case <-l.ctx.Done():
		return nil, l.ctx.Err()
	}
}

// LoadMany loads data planes for multiple cluster IDs, leveraging batching and in-memory cache.
func (l *DataPlaneBatchLoader) LoadMany(clusterIDs []string, selectors []model.MeshType) (map[string][]*model.DataPlane, error) {
	if len(clusterIDs) == 0 {
		return make(map[string][]*model.DataPlane), nil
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

	type indexedResult struct {
		cid  string
		data []*model.DataPlane
		err  error
	}

	resultsChan := make(chan indexedResult, len(uniq))
	var wg sync.WaitGroup

	for _, cid := range uniq {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			dps, err := l.Load(id, selectors)
			resultsChan <- indexedResult{cid: id, data: dps, err: err}
		}(cid)
	}

	wg.Wait()
	close(resultsChan)

	resultMap := make(map[string][]*model.DataPlane, len(uniq))
	for res := range resultsChan {
		if res.err != nil {
			return nil, res.err
		}
		resultMap[res.cid] = res.data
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
