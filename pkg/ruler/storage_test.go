// SPDX-License-Identifier: AGPL-3.0-only

package ruler

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/go-kit/log"
	"github.com/grafana/dskit/cache"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/prometheus/model/rulefmt"
	"github.com/stretchr/testify/require"
	"github.com/thanos-io/objstore"

	"github.com/grafana/mimir/pkg/ruler/rulespb"
	"github.com/grafana/mimir/pkg/ruler/rulestore/bucketclient"
	"github.com/grafana/mimir/pkg/storage/tsdb/bucketcache"
)

type debugCache struct {
	cache.Cache
}

func (c debugCache) SetAsync(key string, value []byte, ttl time.Duration, opts ...cache.Option) {
	fmt.Printf("SET %s\n", key)
	c.Cache.SetAsync(key, value, ttl, opts...)
}

func (c debugCache) GetMulti(ctx context.Context, keys []string, opts ...cache.Option) map[string][]byte {
	result := c.Cache.GetMulti(ctx, keys, opts...)
	for key, value := range result {
		fmt.Printf("GOT %s len=%d\n", key, len(value))
	}
	fmt.Printf("GET %v hits=%d\n", keys, len(result))
	return result
}

func TestIsNotTenantsDir(t *testing.T) {
	for _, tc := range []struct {
		name string
		want bool
	}{
		{name: "", want: false},
		{name: bucketclient.RulesPrefix + "/", want: false},
		{name: bucketclient.RulesPrefix + "/tenant/", want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, isNotTenantsDir(tc.name))
		})
	}
}

func TestTenantListingBypassesCache(t *testing.T) {
	mockCache := cache.NewInstrumentedMockCache()
	cacheCfg := bucketcache.NewCachingBucketConfig()
	cacheCfg.CacheIter("iter", debugCache{mockCache}, isNotTenantsDir, time.Hour, bucketcache.SnappyIterCodec{IterCodec: bucketcache.JSONIterCodec{}})
	cacheCfg.CacheGet("rule-group", mockCache, isRuleGroup, 1024*1024, time.Hour, time.Hour, time.Hour)

	cachedBucket, err := bucketcache.NewCachingBucket("ruler", "ruler", objstore.NewInMemBucket(), cacheCfg, log.NewNopLogger(), prometheus.NewPedanticRegistry())
	require.NoError(t, err)
	store := bucketclient.NewBucketRuleStore(cachedBucket, nil, log.NewNopLogger())

	group := rulespb.ToProto("tenant-1", "namespace", rulefmt.RuleGroup{Name: "group"})
	require.NoError(t, store.SetRuleGroup(t.Context(), group.User, group.Namespace, group))

	stores := mockCache.CountStoreCalls()
	fetches := mockCache.CountFetchCalls()
	users, err := store.ListAllUsers(t.Context())
	require.NoError(t, err)
	require.Equal(t, []string{"tenant-1"}, users)
	require.Equal(t, stores, mockCache.CountStoreCalls())
	require.Equal(t, fetches, mockCache.CountFetchCalls())

	group = rulespb.ToProto("tenant-2", "namespace", rulefmt.RuleGroup{Name: "group"})
	require.NoError(t, store.SetRuleGroup(t.Context(), group.User, group.Namespace, group))

	stores = mockCache.CountStoreCalls()
	fetches = mockCache.CountFetchCalls()
	users, err = store.ListAllUsers(t.Context())
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"tenant-1", "tenant-2"}, users)
	require.Equal(t, stores, mockCache.CountStoreCalls())
	require.Equal(t, fetches, mockCache.CountFetchCalls())

	stores = mockCache.CountStoreCalls()
	fetches = mockCache.CountFetchCalls()
	groups, err := store.ListRuleGroupsForUserAndNamespace(t.Context(), "tenant-1", "")
	require.NoError(t, err)
	require.Equal(t, rulespb.RuleGroupList{{User: "tenant-1", Namespace: "namespace", Name: "group"}}, groups)
	require.Equal(t, stores+1, mockCache.CountStoreCalls())
	require.Equal(t, fetches+1, mockCache.CountFetchCalls())
	fmt.Printf("DIRECT %v\n", mockCache.GetMulti(t.Context(), []string{"ruler:iter:rules/tenant-1/:recursive"}))

	stores = mockCache.CountStoreCalls()
	fetches = mockCache.CountFetchCalls()
	groups, err = store.ListRuleGroupsForUserAndNamespace(t.Context(), "tenant-1", "")
	require.NoError(t, err)
	require.Equal(t, rulespb.RuleGroupList{{User: "tenant-1", Namespace: "namespace", Name: "group"}}, groups)
	require.Equal(t, stores, mockCache.CountStoreCalls())
	require.Equal(t, fetches, mockCache.CountFetchCalls())
}
