package gateway

import (
	"context"
	"fmt"

	"github.com/KrishnaChaitanya16/Forge/pkg/api/v1alpha1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Cache is an event-driven read cache for Environment CRDs backed by a
// controller-runtime informer. It never polls the API server.
type Cache struct {
	reader client.Reader
}

// NewCache wraps a controller-runtime cache as a read-only Environment source.
func NewCache(c cache.Cache) *Cache {
	return &Cache{reader: c}
}

// Get returns the named Environment or an error if not found.
func (c *Cache) Get(ctx context.Context, name string) (*v1alpha1.Environment, error) {
	var env v1alpha1.Environment
	if err := c.reader.Get(ctx, types.NamespacedName{Name: name}, &env); err != nil {
		return nil, fmt.Errorf("get environment %q: %w", name, err)
	}
	return &env, nil
}

// List returns all Environments.
func (c *Cache) List(ctx context.Context) ([]v1alpha1.Environment, error) {
	var list v1alpha1.EnvironmentList
	if err := c.reader.List(ctx, &list); err != nil {
		return nil, fmt.Errorf("list environments: %w", err)
	}
	return list.Items, nil
}
