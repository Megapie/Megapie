package provider

import (
	"context"
	"testing"
	"time"
)

func TestRemoteBudgetWithoutUpstreamCards(t *testing.T) {
	peer := &fakePeer{hist: []QuotaHistory{}, limits: map[string]string{
		"sk-magpie-office": `{"limited":true,"limit":{"period":"week","costLimit":20,"cost":3,"costLeft":17,"reset":"2030-01-01T00:00:00Z"}}`,
	}}
	remoteQuotaHome(t, peer)
	ctx := context.Background()
	qs := RemoteCards(ctx)
	if len(qs) != 1 || qs[0].Error != "" || qs[0].GatewayKey == nil || qs[0].ReadAt == nil || len(qs[0].Windows) != 1 || qs[0].Windows[0].ResetsAt == nil || qs[0].GatewayKey.CostLeft == nil || *qs[0].GatewayKey.CostLeft != 17 {
		t.Errorf("expected one dated gateway card with $17 left and its reset, got %+v", qs)
	}
	FlushQuotaHistory()
	ForgetRemoteCardsForTest()
	hs := RemoteQuotaHistories(ctx, "7")
	if len(hs) != 1 || hs[0].Provider != "office/~keys" || len(hs[0].Lines) != 1 || hs[0].Lines[0].Name != "Spend this week" || len(hs[0].Lines[0].Points) != 1 || hs[0].Lines[0].Points[0].Left != 85 {
		t.Errorf("expected a saved 85%% remaining point, got %+v", hs)
	}
	if hs := QuotaHistories(time.Time{}, "", ""); len(hs) != 0 {
		t.Errorf("local key history leaked into shared histories: %+v", hs)
	}
	p, err := Find("office")
	if err != nil {
		t.Fatal(err)
	}
	p.Key = "sk-magpie-spare"
	if err := Save(*p); err != nil {
		t.Fatal(err)
	}
	if hs := RemoteQuotaHistories(ctx, "7"); len(hs) != 0 {
		t.Fatalf("a different key saw the previous key's history: %+v", hs)
	}
}

func TestRemoteBudgetKeyHistoriesStaySeparate(t *testing.T) {
	peer := &fakePeer{hist: []QuotaHistory{}, limits: map[string]string{
		"sk-magpie-office":    `{"limited":true,"limit":{"period":"day","tokenLimit":100,"tokens":10,"tokensLeft":90}}`,
		"sk-magpie-home-fice": `{"limited":true,"limit":{"period":"day","tokenLimit":100,"tokens":40,"tokensLeft":60}}`,
	}}
	remoteQuotaHome(t, peer)
	p, err := Find("office")
	if err != nil {
		t.Fatal(err)
	}
	p.Keys = []KeyAccount{{Key: "sk-magpie-home-fice"}}
	if err := Save(*p); err != nil {
		t.Fatal(err)
	}
	qs := RemoteCards(t.Context())
	hs := RemoteQuotaHistories(t.Context(), "7")
	if len(hs) != 2 || len(qs) != 2 || qs[0].User == qs[1].User {
		t.Fatalf("indistinguishable keys: cards %d histories %d", len(qs), len(hs))
	}
	for i, want := range []float64{90, 60} {
		found := false
		for _, h := range hs {
			if h.User == qs[i].User && len(h.Lines) == 1 && len(h.Lines[0].Points) == 1 && h.Lines[0].Points[0].Left == want {
				found = true
			}
		}
		if !found {
			t.Errorf("key %d did not see its own history", i)
		}
	}
}
