package gateway

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/routes"
)

func TestSimpleGroupRoundRobinMachines(t *testing.T) {
	fresh(t)
	routes.Forget()
	a, b := &keyed{}, &keyed{}
	serveOn(t, "spark-a", "a", []string{"qwen"}, a, "a2", "a3")
	serveOn(t, "spark-b", "b", []string{"qwen"}, b)
	mode, on := provider.Rotate, true
	if err := provider.ConfigureGroup("auto-qwen", nil, &mode, &on); err != nil {
		t.Fatal(err)
	}
	s := New()
	var got []string
	for i := 0; i < 6; i++ {
		na, nb := len(a.tried), len(b.tried)
		status, body := postAs(t, s, "", fmt.Sprintf(`{"model":"auto/qwen","messages":[{"role":"user","content":"request %d"}]}`, i))
		if status != 200 {
			t.Fatalf("one shot %d: %d %s", i, status, body)
		}
		switch {
		case len(a.tried) == na+1 && len(b.tried) == nb:
			got = append(got, "a")
		case len(b.tried) == nb+1 && len(a.tried) == na:
			got = append(got, "b")
		default:
			t.Fatalf("wrong number of requests: %v %v", a.tried, b.tried)
		}
	}
	if !slices.Equal(got, []string{"a", "b", "a", "b", "a", "b"}) {
		t.Fatalf("requests: %v", got)
	}
}

func TestSimpleGroupFailover(t *testing.T) {
	fresh(t)
	routes.Forget()
	a, b := &keyed{fail: map[string]int{"a": 429}}, &keyed{}
	serveOn(t, "spark-a", "a", []string{"qwen"}, a)
	serveOn(t, "spark-b", "b", []string{"qwen"}, b)
	if err := provider.SwitchGroup("auto-qwen", true); err != nil {
		t.Fatal(err)
	}
	status, body := postAs(t, New(), "", `{"model":"auto/qwen","messages":[{"role":"user","content":"hi"}]}`)
	if status != 200 || !slices.Equal(a.tried, []string{"a"}) || !slices.Equal(b.tried, []string{"b"}) {
		t.Fatalf("failed over: %d %s %v %v", status, body, a.tried, b.tried)
	}
}

func TestSimpleGroupToolRound(t *testing.T) {
	fresh(t)
	routes.Forget()
	a, b := &keyed{}, &keyed{}
	serveOn(t, "spark-a", "a", []string{"qwen"}, a)
	serveOn(t, "spark-b", "b", []string{"qwen"}, b)
	mode, on := provider.Rotate, true
	if err := provider.ConfigureGroup("auto-qwen", nil, &mode, &on); err != nil {
		t.Fatal(err)
	}
	server := New()
	for i, body := range []string{
		`{"model":"auto/qwen","messages":[{"role":"user","content":"first"}]}`,
		`{"model":"auto/qwen","messages":[{"role":"user","content":"first"},{"role":"assistant","content":null,"tool_calls":[{"id":"abc","type":"function","function":{"name":"test","arguments":"{}"}}]},{"role":"tool","tool_call_id":"abc","content":"ok"}]}`,
		`{"model":"auto/qwen","messages":[{"role":"user","content":"second"}]}`,
	} {
		if code, res := postAs(t, server, "turn-session", body); code != 200 {
			t.Fatalf("step %d: %d %s", i, code, res)
		}
	}
	if !slices.Equal(a.tried, []string{"a", "a"}) || !slices.Equal(b.tried, []string{"b"}) {
		t.Fatalf("tool result changed the next turn: %v / %v", a.tried, b.tried)
	}
}
func TestSimpleGroupRotateProviderKeys(t *testing.T) {
	fresh(t)
	routes.Forget()
	a, b := &keyed{}, &keyed{}
	serveOn(t, "spark-a", "a", []string{"qwen"}, a, "a2")
	serveOn(t, "spark-b", "b", []string{"qwen"}, b, "b2")
	mode, on := provider.Rotate, true
	for _, id := range []string{"spark-a", "spark-b"} {
		if err := provider.SetRouting(id, mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := provider.ConfigureGroup("auto-qwen", nil, &mode, &on); err != nil {
		t.Fatal(err)
	}
	s := New()
	for i := range 4 {
		if code, res := postAs(t, s, "", fmt.Sprintf(`{"model":"auto/qwen","messages":[{"role":"user","content":"request %d"}]}`, i)); code != 200 {
			t.Fatalf("step %d: %d %s", i, code, res)
		}
	}
	if !slices.Equal(a.tried, []string{"a", "a2"}) || !slices.Equal(b.tried, []string{"b", "b2"}) {
		t.Fatalf("key skipped: %v / %v", a.tried, b.tried)
	}
}

func TestSimpleGroupOutputCeiling(t *testing.T) {
	fresh(t)
	sent := make(chan int, 3)
	up := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Max int `json:"max_tokens"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		sent <- body.Max
		(&keyed{}).ServeHTTP(w, r)
	})
	for _, p := range []struct {
		id    string
		limit int
	}{{"a", 16384}, {"b", 8192}} {
		serveOn(t, p.id, p.id, []string{"qwen"}, up)
		if err := provider.SetModelOutput(p.id+"/qwen", p.limit); err != nil {
			t.Fatal(err)
		}
	}
	mode, on := provider.Ordered, true
	if err := provider.ConfigureGroup("auto-qwen", []string{"a/qwen", "b/qwen"}, &mode, &on); err != nil {
		t.Fatal(err)
	}
	s := New()
	for _, q := range []struct {
		id        string
		ask, want int
	}{{"auto/qwen", 12000, 8192}, {"auto/qwen", 1024, 1024}, {"a/qwen", 12000, 12000}} {
		status, body := postAs(t, s, "", fmt.Sprintf(`{"model":%q,"max_tokens":%d,"messages":[{"role":"user","content":"go"}]}`, q.id, q.ask))
		if status != 200 {
			t.Fatalf("%d: %s", status, body)
		}
		select {
		case n := <-sent:
			if n != q.want {
				t.Errorf("%s requested %d, sent %d, want %d", q.id, q.ask, n, q.want)
			}
		default:
			t.Fatal("upstream received no request")
		}
	}
}

func TestSimpleGroupChatGPTAndAnotherProvider(t *testing.T) {
	heads := twoAccounts(t)
	routes.Forget()
	const model = "gpt-6.2-sol"
	if err := provider.SetModels("codex", []string{model}); err != nil {
		t.Fatal(err)
	}
	other := &keyed{}
	serveOn(t, "other", "third", []string{model}, other)
	mode, on := provider.Rotate, true
	used := map[string]float64{"me@example.com": 95, "spare@example.com": 20}
	capUsage(t, used)
	if err := provider.SetRouting("codex", ""); err != nil {
		t.Fatal(err)
	}
	if err := provider.ConfigureGroup(provider.AutoGroupID(model), []string{"codex/" + model, "other/" + model}, &mode, &on); err != nil {
		t.Fatal(err)
	}
	s := New()
	for i := range 6 {
		if i == 3 {
			used["me@example.com"], used["spare@example.com"] = 20, 95
		}
		ask := fmt.Sprintf(`{"model":"auto/%s","messages":[{"role":"user","content":"request %d"}]}`, model, i)
		if code, body := postAs(t, s, "", ask); code != 200 {
			t.Fatalf("step %d: %d %s", i, code, body)
		}
		if len(*heads) != 1+i/2 || len(other.tried) != (i+1)/2 {
			t.Fatalf("step %d: ChatGPT %d, other %d", i, len(*heads), len(other.tried))
		}
	}
	var got []string
	for _, header := range *heads {
		got = append(got, header.Get("chatgpt-account-id"))
	}
	if !slices.Equal(got, []string{"acct-2", "acct-2", "acct-1"}) {
		t.Fatalf("ChatGPT should follow quota, got %v", got)
	}
}
