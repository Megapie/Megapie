package gateway

import (
	"testing"
	"time"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

// restAs rests ids (a provider, a key, or a provider's model) as routing
// does after the vendor said why, for an hour.
func restAs(t *testing.T, why string, ids ...string) {
	t.Helper()
	restingUntil.Lock()
	defer restingUntil.Unlock()
	for _, id := range ids {
		restingUntil.m[id] = time.Now().Add(time.Hour)
		restingUntil.note[id] = Rest{Why: why, Status: 429, By: "window"}
	}
	t.Cleanup(func() {
		restingUntil.Lock()
		defer restingUntil.Unlock()
		for _, id := range ids {
			delete(restingUntil.m, id)
			delete(restingUntil.note, id)
		}
	})
}

// Image recognition left to magpie picks a describer with allowance left
// over one out of it, whatever their order: the cheaper key's describer
// out of quota, resting after a refusal or read used up alike, gives way
// to the dearer one (#1801, hibaliqya-yonma: each image went on to an
// account at 100% and was refused 429). A rate limit isn't out of
// allowance. With every one out, one is still named, so agents are still
// told images are described.
func TestGroupDraftModelPassesOverOneOut(t *testing.T) {
	fresh(t)
	for id, price := range map[string]float64{"cheap": 1, "dear": 5} {
		if err := provider.Save(provider.Provider{ID: id, Name: id, Chat: "http://" + id + ".invalid/v1", Key: id + "-key", Models: []string{"eye"}}); err != nil {
			t.Fatal(err)
		}
		if err := catalog.SaveLive(id, "http://"+id+".invalid/v1", []catalog.Model{
			{ID: "eye", Images: true, ImageInput: imageInputBool(true), Price: &catalog.Price{Input: price, Output: price}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	windows := map[string]provider.Allowance{}
	keyWindows(t, windows)
	if m := GroupDraftModel(); m != "cheap/eye" {
		t.Fatalf("GroupDraftModel = %q, want the cheaper", m)
	}
	restAs(t, failRate, "cheap")
	if m := GroupDraftModel(); m != "cheap/eye" {
		t.Fatalf("GroupDraftModel = %q with cheap only rate limited", m)
	}
	restAs(t, failQuota, "cheap")
	if m := GroupDraftModel(); m != "dear/eye" {
		t.Fatalf("GroupDraftModel = %q with cheap out of quota", m)
	}
	restAs(t, failCredit, "dear")
	if m := GroupDraftModel(); m != "cheap/eye" {
		t.Fatalf("GroupDraftModel = %q with every one out", m)
	}
	if _, ready := groupDraftModel(); ready {
		t.Fatal("a pick out of allowance said to be ready")
	}

	// used up as last read, before any refusal
	restingUntil.Lock()
	restingUntil.m = map[string]time.Time{}
	restingUntil.Unlock()
	windows["cheap-key"] = week(100, time.Now().Add(time.Hour))
	if m := GroupDraftModel(); m != "dear/eye" {
		t.Fatalf("GroupDraftModel = %q with cheap's week used up", m)
	}
	windows["cheap-key"] = week(100, time.Now().Add(-time.Hour))
	if m := GroupDraftModel(); m != "cheap/eye" {
		t.Fatalf("GroupDraftModel = %q after cheap's week renewed", m)
	}

	// out for one model only: the same provider's other one that sees
	p, err := provider.Find("cheap")
	if err != nil {
		t.Fatal(err)
	}
	p.Models = append(p.Models, "other-eye")
	if err := provider.Save(*p); err != nil {
		t.Fatal(err)
	}
	if err := catalog.SaveLive(p.ID, p.Chat, []catalog.Model{
		{ID: "eye", Images: true, Price: &catalog.Price{Input: 1, Output: 1}},
		{ID: "other-eye", Images: true, Price: &catalog.Price{Input: 2, Output: 2}},
	}); err != nil {
		t.Fatal(err)
	}
	restAs(t, failQuota, "cheap/eye")
	if m := GroupDraftModel(); m != "cheap/other-eye" {
		t.Fatalf("GroupDraftModel = %q with only cheap/eye out", m)
	}
}

// The tier is kept among describers with allowance: a Claude account goes
// before an API key, but not once its five hours are used up.
func TestGroupDraftModelTierAmongThoseWithAllowance(t *testing.T) {
	codexSignedIn(t)
	used := map[string]float64{"me@example.com": 20}
	capUsage(t, used)
	if err := provider.Save(provider.Provider{ID: "keyed", Name: "keyed", Chat: "http://keyed.invalid/v1", Key: "k", Models: []string{"eye"}}); err != nil {
		t.Fatal(err)
	}
	if err := catalog.SaveLive("keyed", "http://keyed.invalid/v1", []catalog.Model{{ID: "eye", Images: true, ImageInput: imageInputBool(true)}}); err != nil {
		t.Fatal(err)
	}
	if err := catalog.SaveLive("codex", provider.CodexBase, []catalog.Model{{ID: "gpt-6-luna", Images: true, ImageInput: imageInputBool(true)}}); err != nil {
		t.Fatal(err)
	}
	if got := GroupDraftModel(); got != "codex/gpt-6-luna" {
		t.Fatalf("GroupDraftModel = %q, want the Codex account's first", got)
	}
	used["me@example.com"] = 100
	if got := GroupDraftModel(); got != "keyed/eye" {
		t.Fatalf("GroupDraftModel = %q with the Codex account's five hours used up", got)
	}
}

// spentModel is out only when every account routing would try is: a
// spare with room keeps the model, and a pool of one model's own leaves
// the account's others in theirs.
func TestSpentModelAcrossAccounts(t *testing.T) {
	codexSignedIn(t, "spare@example.com")
	used := map[string]float64{"me@example.com": 100, "spare@example.com": 20}
	capUsage(t, used)
	p, err := provider.Find("codex")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if _, spent := spentModel(*p, "gpt-6.1-sol", provider.Chat, now); spent {
		t.Fatal("a spare account has allowance")
	}
	used["spare@example.com"] = 100
	if back, spent := spentModel(*p, "gpt-6.1-sol", provider.Chat, now); !spent || back.IsZero() {
		t.Fatalf("both accounts are out: %v %v", spent, back)
	}

	claude := provider.Provider{ID: "claude", Account: &provider.Account{Agent: "claude", User: "me@example.com"}}
	if _, spent := spentModel(claude, "claude-haiku-5-5", provider.Chat, now); !spent {
		t.Fatal("Haiku kept with Claude's five hours used up")
	}
	allowances = func(string) map[string]provider.Allowance {
		return map[string]provider.Allowance{"me@example.com": {{Used: 100, Resets: now.Add(time.Hour), Model: "opus"}}}
	}
	if _, spent := spentModel(claude, "claude-haiku-5-5", provider.Chat, now); spent {
		t.Fatal("Opus's own pool left Haiku out")
	}
	if _, spent := spentModel(claude, "claude-opus-5", provider.Chat, now); !spent {
		t.Fatal("Opus kept with its own pool used up")
	}
}
