// Copyright 2026 The LUCI Authors.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package app

import (
	"context"
	"sync"

	"golang.org/x/sync/singleflight"

	rdbpb "go.chromium.org/luci/resultdb/proto/v1"
)

// Cache is a concurrency-safe, singleflight-deduplicated in-memory cache scoped
// to a single CLI Session. Transient fetch errors are not cached so subsequent
// lookups can retry.
type Cache struct {
	mu                sync.RWMutex
	sf                singleflight.Group
	rootInvocations   map[string]*rdbpb.RootInvocation
	legacyInvocations map[string]*rdbpb.Invocation
	workUnits         map[string]*rdbpb.WorkUnit
	ancestors         map[string][]*rdbpb.WorkUnit
	schemes           map[string]*rdbpb.Scheme
}

// NewCache initializes an empty Cache.
func NewCache() *Cache {
	return &Cache{
		rootInvocations:   make(map[string]*rdbpb.RootInvocation),
		legacyInvocations: make(map[string]*rdbpb.Invocation),
		workUnits:         make(map[string]*rdbpb.WorkUnit),
		ancestors:         make(map[string][]*rdbpb.WorkUnit),
		schemes:           make(map[string]*rdbpb.Scheme),
	}
}

// RootInvocation returns the cached RootInvocation for name, or invokes fetch
// deduplicated across concurrent callers.
func (c *Cache) RootInvocation(ctx context.Context, name string, fetch func(context.Context) (*rdbpb.RootInvocation, error)) (*rdbpb.RootInvocation, error) {
	return doCached(
		ctx,
		c,
		"rootinv:"+name,
		func() (*rdbpb.RootInvocation, bool) {
			v, ok := c.rootInvocations[name]
			return v, ok
		},
		func(v *rdbpb.RootInvocation) {
			c.rootInvocations[name] = v
		},
		fetch,
	)
}

// PutRootInvocation stores a pre-fetched RootInvocation in the cache.
func (c *Cache) PutRootInvocation(name string, inv *rdbpb.RootInvocation) {
	if c == nil || name == "" || inv == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rootInvocations[name] = inv
}

// LegacyInvocation returns the cached legacy Invocation for name, or invokes
// fetch deduplicated across concurrent callers.
func (c *Cache) LegacyInvocation(ctx context.Context, name string, fetch func(context.Context) (*rdbpb.Invocation, error)) (*rdbpb.Invocation, error) {
	return doCached(
		ctx,
		c,
		"legacyinv:"+name,
		func() (*rdbpb.Invocation, bool) {
			v, ok := c.legacyInvocations[name]
			return v, ok
		},
		func(v *rdbpb.Invocation) {
			c.legacyInvocations[name] = v
		},
		fetch,
	)
}

// PutLegacyInvocation stores a pre-fetched legacy Invocation in the cache.
func (c *Cache) PutLegacyInvocation(name string, inv *rdbpb.Invocation) {
	if c == nil || name == "" || inv == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.legacyInvocations[name] = inv
}

// WorkUnit returns the cached WorkUnit for name, or invokes fetch deduplicated
// across concurrent callers.
func (c *Cache) WorkUnit(ctx context.Context, name string, fetch func(context.Context) (*rdbpb.WorkUnit, error)) (*rdbpb.WorkUnit, error) {
	return doCached(
		ctx,
		c,
		"wu:"+name,
		func() (*rdbpb.WorkUnit, bool) {
			v, ok := c.workUnits[name]
			return v, ok
		},
		func(v *rdbpb.WorkUnit) {
			c.workUnits[name] = v
		},
		fetch,
	)
}

// PutWorkUnit stores a pre-fetched WorkUnit in the cache.
func (c *Cache) PutWorkUnit(name string, wu *rdbpb.WorkUnit) {
	if c == nil || name == "" || wu == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.workUnits[name] = wu
}

// Ancestors returns cached ancestor WorkUnits for name, or invokes fetch
// deduplicated across concurrent callers. Fetched ancestor WorkUnits also
// populate individual WorkUnit cache entries by name.
func (c *Cache) Ancestors(ctx context.Context, name string, fetch func(context.Context) ([]*rdbpb.WorkUnit, error)) ([]*rdbpb.WorkUnit, error) {
	return doCached(
		ctx,
		c,
		"anc:"+name,
		func() ([]*rdbpb.WorkUnit, bool) {
			v, ok := c.ancestors[name]
			return v, ok
		},
		func(v []*rdbpb.WorkUnit) {
			c.storeAncestorsLocked(name, v)
		},
		fetch,
	)
}

// PutAncestors stores pre-fetched ancestor WorkUnits in the cache and also
// populates individual WorkUnit entries by name.
func (c *Cache) PutAncestors(name string, ancestors []*rdbpb.WorkUnit) {
	if c == nil || name == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.storeAncestorsLocked(name, ancestors)
}

func (c *Cache) storeAncestorsLocked(name string, ancestors []*rdbpb.WorkUnit) {
	c.ancestors[name] = ancestors
	for _, wu := range ancestors {
		if wu.GetName() != "" {
			c.workUnits[wu.GetName()] = wu
		}
	}
}

// Scheme returns the cached ResultDB Scheme for name, or invokes fetch
// deduplicated across concurrent callers.
func (c *Cache) Scheme(ctx context.Context, name string, fetch func(context.Context) (*rdbpb.Scheme, error)) (*rdbpb.Scheme, error) {
	return doCached(
		ctx,
		c,
		"scheme:"+name,
		func() (*rdbpb.Scheme, bool) {
			v, ok := c.schemes[name]
			return v, ok
		},
		func(v *rdbpb.Scheme) {
			c.schemes[name] = v
		},
		fetch,
	)
}

// PutScheme stores a pre-fetched ResultDB Scheme in the cache.
func (c *Cache) PutScheme(name string, scheme *rdbpb.Scheme) {
	if c == nil || name == "" || scheme == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.schemes[name] = scheme
}

func doCached[T any](ctx context.Context, c *Cache, sfKey string, read func() (T, bool), write func(T), fetch func(context.Context) (T, error)) (T, error) {
	if c == nil {
		return fetch(ctx)
	}
	c.mu.RLock()
	if val, ok := read(); ok {
		c.mu.RUnlock()
		return val, nil
	}
	c.mu.RUnlock()

	raw, err, _ := c.sf.Do(sfKey, func() (any, error) {
		c.mu.RLock()
		if val, ok := read(); ok {
			c.mu.RUnlock()
			return val, nil
		}
		c.mu.RUnlock()

		val, fetchErr := fetch(ctx)
		if fetchErr != nil {
			return nil, fetchErr
		}
		c.mu.Lock()
		write(val)
		c.mu.Unlock()
		return val, nil
	})
	if err != nil {
		var zero T
		return zero, err
	}
	return raw.(T), nil
}
