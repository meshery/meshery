package handlers

import (
	"sync"
	"testing"

	meshmodel "github.com/meshery/meshkit/models/meshmodel/registry"
)

func TestHandler_RegistryManagerConcurrentAccess(t *testing.T) {
	initial := &meshmodel.RegistryManager{}
	replacement := &meshmodel.RegistryManager{}
	h := &Handler{registryManager: initial}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				got := h.GetRegistryManager()
				if got != initial && got != replacement {
					t.Errorf("unexpected registryManager pointer: %p", got)
					return
				}
			}
		}()
	}

	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				if (id+j)%2 == 0 {
					h.SetRegistryManager(replacement)
				} else {
					h.SetRegistryManager(initial)
				}
			}
		}(i)
	}

	wg.Wait()
}
