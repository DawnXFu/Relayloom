package desktop

import (
	"fmt"
	"testing"
	"time"
)

func TestStorePendingSweepsExpiredTokens(t *testing.T) {
	service := &PolicyService{pending: make(map[string]*pendingPolicyDelete)}
	service.pending["expired"] = &pendingPolicyDelete{expires: time.Now().Add(-time.Minute)}

	service.storePending("fresh", &pendingPolicyDelete{expires: time.Now().Add(time.Minute)})

	if _, ok := service.pending["expired"]; ok {
		t.Fatal("expired pending token was not swept")
	}
	if _, ok := service.pending["fresh"]; !ok {
		t.Fatal("fresh pending token was not stored")
	}
}

func TestStorePendingEvictsOldestWhenFull(t *testing.T) {
	service := &PolicyService{pending: make(map[string]*pendingPolicyDelete)}
	base := time.Now()
	for index := 0; index < maxPendingDeletes; index++ {
		service.storePending(fmt.Sprintf("token-%d", index), &pendingPolicyDelete{
			expires: base.Add(time.Duration(index+1) * time.Minute),
		})
	}
	service.storePending("overflow", &pendingPolicyDelete{expires: base.Add(time.Hour)})

	if len(service.pending) != maxPendingDeletes {
		t.Fatalf("expected pending map capped at %d, got %d", maxPendingDeletes, len(service.pending))
	}
	if _, ok := service.pending["token-0"]; ok {
		t.Fatal("expected the soonest-expiring token to be evicted")
	}
	if _, ok := service.pending["overflow"]; !ok {
		t.Fatal("expected the newly stored token to be retained")
	}
}
