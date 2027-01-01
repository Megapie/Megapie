package provider

import (
	"net/http"
	"strings"
	"time"

	"github.com/tidwall/gjson"
)

type QuotaExhaustion struct {
	ResetsAt time.Time // zero when the provider gave no reset time
}

func accountQuotaHeader(name, value string) bool {
	switch strings.ToLower(name) {
	case "x-codex-active-limit":
		return value == "codex"
	case "x-ratelimit-scope", "ratelimit-scope":
		return value == "account"
	}
	return true
}

func quotaObject(obj gjson.Result, envelope bool) bool {
	if !obj.IsObject() {
		return false
	}
	keys := map[string]bool{}
	valid := true
	obj.ForEach(func(k, v gjson.Result) bool {
		key := k.String()
		switch key {
		case "error":
			valid = envelope
		case "type", "code", "plan_type", "message", "param", "request_id", "event_id", "resets_at", "resets_in_seconds", "additional_message":
			valid = !v.IsArray() && !v.IsObject()
		case "status", "status_code":
			valid = v.String() == "429"
		case "scope":
			valid = v.String() == "account"
		case "headers":
			valid = v.IsObject()
			if valid {
				v.ForEach(func(name, value gjson.Result) bool {
					valid = accountQuotaHeader(name.String(), value.String())
					return valid
				})
			}
		default:
			valid = false
		}
		if !valid || keys[key] {
			valid = false
			return false
		}
		keys[key] = true
		return true
	})
	return valid
}

// A status or a retry delay cannot identify the owner of a quota.
// Only a refusal of the account's own allowance may change accounts.
func (p *Provider) ExhaustedAccountQuota(status int, h http.Header, body []byte, now time.Time) *QuotaExhaustion {
	if status != http.StatusTooManyRequests || p.Account == nil || p.Account.Agent == "" || p.Account.User == "" || p.IsRemoteMagpie() {
		return nil
	}
	if len(body) > 1<<20 || !gjson.ValidBytes(body) {
		return nil
	}
	doc := gjson.ParseBytes(body)
	e := doc.Get("error")
	if !quotaObject(doc, true) || !quotaObject(e, false) || (doc.Get("type").Exists() && doc.Get("type").String() != "error") {
		return nil
	}
	for name, vs := range h {
		for _, v := range vs {
			if !accountQuotaHeader(name, v) {
				return nil
			}
		}
	}
	for _, key := range []string{"code", "plan_type"} {
		if v := doc.Get(key); v.Exists() && v.String() != e.Get(key).String() {
			return nil
		}
	}
	code, kind := e.Get("code").String(), e.Get("type").String()
	personal := false
	if p.Account.Agent == "codex" {
		switch strings.ToLower(e.Get("plan_type").String()) {
		case "free", "go", "plus", "pro":
			personal = true
		case "":
		default:
			return nil
		}
	}
	account := e.Get("scope").String() == "account"
	switch kind {
	case "usage_limit_reached":
		if (!account && !personal) || (code != "" && code != "usage_limit_reached" && code != "account_quota_exhausted") {
			return nil
		}
	case "", "account_quota_exhausted":
		if !account || code != "account_quota_exhausted" {
			return nil
		}
	default:
		return nil
	}
	var until time.Time
	const year = 365 * 24 * time.Hour
	if at := e.Get("resets_at").Int(); at > now.Unix() && at <= now.Add(year).Unix() {
		until = time.Unix(at, 0)
	} else if d := e.Get("resets_in_seconds").Int(); d > 0 && d <= int64(year/time.Second) {
		until = now.Add(time.Duration(d) * time.Second)
	}
	return &QuotaExhaustion{ResetsAt: until}
}
