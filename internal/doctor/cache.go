package doctor

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"slices"
	"strings"
	"time"

	"go.laravel.com/cache"

	"github.com/panniercms/pannier/internal/brand"
)

// Cache writes, reads and forgets a value in the cache store, and
// takes and releases a lock there. Rate limits, sign-in lockouts, agent
// limits and the redirects' reload token all use the store, so a store that
// does not work fails those requests: on the database store, a cache table
// on a DB_CACHE_CONNECTION that pannier:migrate does not reach, or one
// renamed with DB_CACHE_TABLE after the tables were made.
func Cache(e *Env) []Result {
	c := e.Cache
	if c == nil {
		c = cacheOf(e.Ctx)
	}
	if c == nil {
		return nil // no application, as in some tests
	}
	store := NotSet(e.Config.Cache.Store)
	if err := probeCache(e.Ctx, c, e.Wait); err != nil {
		fix := "check CACHE_STORE and the store's connection"
		if usesDatabaseCache(e) {
			fix = "run `" + brand.Slug + ":migrate`, which makes the cache tables (DB_CACHE_TABLE and DB_CACHE_LOCK_TABLE) on the default database; with DB_CACHE_CONNECTION or DB_CACHE_LOCK_CONNECTION, make them on that database with Laravel Go's cache.CreateTables"
		}
		return []Result{Fail("cache", "the "+store+" cache store does not work, so rate-limited requests and agent tool calls fail: "+err.Error(), fix)}
	}
	return []Result{OK("cache", "the %s store works", store)}
}

// probeCache uses c as a request would, under a key of its own.
func probeCache(ctx context.Context, c *cache.Cache, wait time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	key := "pannier-doctor:" + hex.EncodeToString(b)
	if err := c.Put(ctx, key, true, time.Minute); err != nil {
		return err
	}
	if _, err := c.Has(ctx, key); err != nil {
		return err
	}
	if err := c.Forget(ctx, key); err != nil {
		return err
	}
	lock := c.Lock(key, time.Minute)
	if _, err := lock.Acquire(ctx); err != nil {
		return err
	}
	_, err := lock.Release(ctx)
	return err
}

func usesDatabaseCache(e *Env) bool {
	switch strings.ToLower(e.Config.Cache.Store) {
	case "database":
		return true
	case "failover":
		return slices.Contains(e.Config.Cache.FailoverStores, "database")
	}
	return false
}

// cacheOf is the application's cache, or nil when ctx carries none.
func cacheOf(ctx context.Context) (c *cache.Cache) {
	defer func() {
		if recover() != nil {
			c = nil
		}
	}()
	return cache.From(ctx)
}
