package gateway

import (
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// restartNotices is a magpie started again: the notices in memory are
// gone, and the file is read as ListenAndServe reads it.
func restartNotices() {
	limitNotices.Lock()
	limitNotices.m = map[string]LimitNotice{}
	limitNotices.Unlock()
	noticesSaving.Lock()
	noticesSaving.path, noticesSaving.last, noticesSaving.loaded = "", "", nil
	noticesSaving.Unlock()
	loadNotices()
}

// limitedAccount is a subscription account as a candidate, its windows
// unread.
func limitedAccount(t *testing.T) candidate {
	t.Helper()
	fresh(t)
	stale := staleAllowance
	staleAllowance = func(string, string) {}
	t.Cleanup(func() { staleAllowance = stale })
	p := provider.Provider{ID: "workbuddy-ai", Account: &provider.Account{Agent: "workbuddy-ai", User: "Me@Example.com"}}
	return candidate{p: p, model: "glm-5.3", rest: "workbuddy-ai#me@example.com"}
}

func noticeOf(t *testing.T, key string) (LimitNotice, bool) {
	t.Helper()
	ns := LimitNoticesUnder(key)
	for _, n := range ns {
		if n.Key == key {
			return n, true
		}
	}
	return LimitNotice{}, false
}
