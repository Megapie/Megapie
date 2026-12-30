package gateway

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/usage"
)

type servedProbe struct {
	OK         bool
	Got, Error string
	Millis     int64
}

// relayTap collects the usage records of one check call: what the
// provider counted, the model its reply named and how long it took are
// what the gateway records, read here rather than parsed from a reply
// each protocol words its own way.
type relayTap struct {
	mu   sync.Mutex
	recs []usage.Record
}

type relayTapKey struct{}

func tapUsage(r *http.Request, rec usage.Record) {
	if t, _ := r.Context().Value(relayTapKey{}).(*relayTap); t != nil {
		t.mu.Lock()
		t.recs = append(t.recs, rec)
		t.mu.Unlock()
	}
}

// relayCountTo is how far the count call counts: long enough for a speed
// to be measured, short enough to cost a few hundred tokens.
const relayCountTo = 40

func (s *Server) checkServedModel(ctx context.Context, ref, prompt, effort, pin string, hear *servedModelCheck) (servedProbe, *usage.Record) {
	var p servedProbe
	body := map[string]any{
		"model":      ref,
		"stream":     true,
		"max_tokens": replyRoom(400, effort),
		"messages":   []map[string]string{{"role": "user", "content": prompt}},
	}
	if effort != "" {
		body["reasoning_effort"] = effort
	}
	b, _ := json.Marshal(body)
	tap := &relayTap{}
	ctx = context.WithValue(ctx, relayTapKey{}, tap)
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, URL()+"/v1/chat/completions", bytes.NewReader(b))
	req.RemoteAddr = "127.0.0.1:0"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+TokenFor(CheckAgent))
	if pin != "" {
		req.Header.Set(AccountHeader, pin)
	}
	if hear != nil {
		l := &headerLog{in: req.Header.Clone(), hear: hear.answered}
		req = req.WithContext(context.WithValue(ctx, headerLogKey{}, l))
	}
	start := time.Now()
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	p.Millis = time.Since(start).Milliseconds()
	if rec.Code != http.StatusOK {
		p.Error = provider.APIError(rec.Body.Bytes(), http.StatusText(rec.Code))
	} else {
		text, msg := readChatStream(rec.Body.Bytes())
		p.Got = text
		switch {
		case msg != "":
			p.Error = msg
		case p.Got == "":
			p.Error = "the answer was empty"
		default:
			p.OK = true
		}
	}
	tap.mu.Lock()
	recs := tap.recs
	tap.mu.Unlock()
	var answered *usage.Record
	for _, r := range recs {
		if r.Failed() || r.Status >= 400 {
			continue
		}
		answered = &r
	}
	if len(p.Got) > 400 {
		p.Got = p.Got[:400] + "…"
	}
	return p, answered
}

func readChatStream(b []byte) (text string, errMsg string) {
	var sb strings.Builder
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 64<<10), 8<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		data, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue
		}
		data = strings.TrimSpace(data)
		if data == "[DONE]" {
			break
		}
		var ev struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(data), &ev) != nil {
			continue
		}
		if ev.Error != nil && ev.Error.Message != "" {
			errMsg = ev.Error.Message
		}
		for _, c := range ev.Choices {
			sb.WriteString(c.Delta.Content)
		}
	}
	return strings.TrimSpace(sb.String()), errMsg
}

const CheckAgent = "check"
