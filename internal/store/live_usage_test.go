package store

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"
)

// Instances write their own rows; many writing the same keys and buckets at once, while
// others prune, must neither deadlock nor lose a count.
func TestLiveUsageConcurrentInstancesNeitherBlockNorLoseCounts(t *testing.T) {
	db := openStoreForTest(t)
	defer db.Close()
	ctx := context.Background()
	const instances, rounds, keys = 6, 20, 40
	base := time.Now().Unix()
	base -= base % LiveUsageBucketSeconds
	bucket := base - LiveUsageBucketSeconds
	var wg sync.WaitGroup
	errs := make(chan error, instances*rounds*2)
	for i := range instances {
		wg.Add(1)
		go func() {
			defer wg.Done()
			instance := fmt.Sprintf("pod-%d", i)
			for r := range rounds {
				rows := make([]LiveUsageBucket, 0, keys)
				for k := range keys {
					// Opposite key orders between instances, which must not matter.
					id := k
					if i%2 == 1 {
						id = keys - 1 - k
					}
					rows = append(rows, LiveUsageBucket{APIKeyID: fmt.Sprintf("key_%03d", id), Requests: 1, Tokens: 10, Errors: int64(r % 2)})
				}
				if err := db.InsertLiveUsageBuckets(ctx, instance, bucket, rows); err != nil {
					errs <- err
				}
				if _, err := db.PruneLiveUsageBuckets(ctx, instance, bucket-LiveUsageRetentionSeconds, r%5 == 0); err != nil {
					errs <- err
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("concurrent live usage write: %v", err)
	}
	win, err := db.LiveUsage(ctx, bucket, base, nil)
	if err != nil {
		t.Fatal(err)
	}
	if win.Instances != instances || len(win.Keys) != keys {
		t.Fatalf("instances %d keys %d", win.Instances, len(win.Keys))
	}
	for _, k := range win.Keys {
		if k.Requests != instances*rounds || k.Tokens != instances*rounds*10 || k.Errors != instances*rounds/2 || k.LastBucket != bucket {
			t.Fatalf("key %s = %+v", k.APIKeyID, k)
		}
	}
}

func TestLiveUsagePruneKeepsTheWindowAndOtherInstances(t *testing.T) {
	db := openStoreForTest(t)
	defer db.Close()
	ctx := context.Background()
	old, recent := int64(1_000), int64(100_000)
	for _, inst := range []string{"a", "b"} {
		for _, b := range []int64{old, recent} {
			if err := db.InsertLiveUsageBuckets(ctx, inst, b, []LiveUsageBucket{{APIKeyID: "k", Requests: 1}}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if n, err := db.PruneLiveUsageBuckets(ctx, "a", recent, false); err != nil || n != 1 {
		t.Fatalf("own prune: %d %v", n, err)
	}
	if n, err := db.PruneLiveUsageBuckets(ctx, "a", recent, true); err != nil || n != 1 {
		t.Fatalf("all-instance prune removes the gone instance's old row only: %d %v", n, err)
	}
	win, err := db.LiveUsage(ctx, 0, recent+LiveUsageBucketSeconds, nil)
	if err != nil || len(win.Keys) != 1 || win.Keys[0].Requests != 2 || win.Instances != 2 {
		t.Fatalf("after prune = %+v %v", win, err)
	}
}
