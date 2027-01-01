package gateway

import (
	"os"
	"slices"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

func TestReportedLoadKeepsAccountOrder(t *testing.T) {
	fresh(t)
	if err := os.MkdirAll(settings.Dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings.Path(), []byte(`{"busyLoad":80}`), 0o600); err != nil {
		t.Fatal(err)
	}
	plugin.ForgetLoads()
	t.Cleanup(plugin.ForgetLoads)
	now := time.Now()
	plugin.NoteLoadsForTest("inhouse", map[string]float64{"m": 85}, now)
	plugin.NoteAccountLoadsForTest("inhouse", "inhouse", map[string]float64{"m": 95}, now)
	plugin.NoteAccountLoadsForTest("inhouse", "inhouse#2", map[string]float64{"m": 20}, now)
	c := func(key string) candidate {
		return candidate{p: provider.PluginAccountForTest("inhouse-plugin", "inhouse", key), model: "m", rest: "inhouse-plugin/m " + key}
	}
	in := []candidate{c("inhouse"), c("inhouse#3"), c("inhouse#2")}
	out, _ := restLast(in, planned{order: make([]Weighed, len(in))})
	var got []string
	for _, x := range out {
		got = append(got, x.p.PluginAccountKey())
	}
	want := []string{"inhouse", "inhouse#3", "inhouse#2"}
	if !slices.Equal(got, want) {
		t.Fatalf("order %v, want %v", got, want)
	}
	for i, key := range want {
		load, _, ok := plugin.AccountLoad("inhouse", key, "m", now)
		if !ok || load != []float64{95, 85, 20}[i] {
			t.Fatalf("reported load of %s: %v, %t", key, load, ok)
		}
	}
}
