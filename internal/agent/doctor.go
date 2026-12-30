package agent

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/provider"
)

// Doctor is what the Agents page says of each agent on this computer that
// magpie set up, for magpie doctor: what keeps it off what magpie set
// (DriftShown), else how many copies of it still run on the models they
// started with. The serving magpie asks it (gateway.Agents.Doctor), as only
// that one knows which requests of an agent reached it.
func Doctor() []gateway.Finding {
	var out []gateway.Finding
	for _, a := range DetectedIn(All()) {
		d := a.DriftShown()
		if d == nil && !a.Wired() {
			continue
		}
		f := gateway.Finding{Check: "agents", About: a.ID, Name: a.Name, State: gateway.DoctorOK}
		if d != nil {
			f.State, f.Why = gateway.DoctorProblem, atHome(d.Detail)
			// what a ChatGPT workspace allows is for the user's own window:
			// this answers whoever holds a gateway key here
			if noticeCodexRules.said(d.Detail) {
				f.Why = "it isn't using MegaPie now; its row in MegaPie's window says why"
			}
		} else if n := len(a.StaleCopiesSeen()); n == 1 {
			f.Why = "a copy of it still runs on the models it started with, until it is reopened"
		} else if n > 1 {
			f.Why = fmt.Sprintf("%d copies of it still run on the models they started with, until they are reopened", n)
		}
		if o := a.doctorOmpOld(); o != nil {
			f.Why = strings.Join(slices.DeleteFunc([]string{f.Why, o.words()}, func(s string) bool { return s == "" }), "; ")
		}
		out = append(out, f)
	}
	if len(out) == 0 {
		out = append(out, gateway.Finding{Check: "agents", State: gateway.DoctorOK, Why: "no agent here is set to MegaPie"})
	}
	return out
}

// doctorOmpOld is what the row's CLI says (CLI.OmpOld) for a row of
// omp's, its profiles' too, without asking a registry again.
func (a *Agent) doctorOmpOld() *OmpOld {
	if id, _, _ := strings.Cut(a.ID, "#"); id != "omp" {
		return nil
	}
	return a.ompOld(ompInUse())
}

// atHome is s with this user's home folder, whose name is often theirs,
// as ~.
func atHome(s string) string {
	if h, err := os.UserHomeDir(); err == nil && len(h) > 1 {
		s = strings.ReplaceAll(s, h, "~")
	}
	return s
}

// DoctorModels is the model each agent on magpie is set to, by agent and
// field: what the doctor's fingerprint holds of them. A field that isn't a
// model's (a sign-in to use, a setting of the user's) is left out, and so
// is the account a model is pinned to.
func DoctorModels() map[string]map[string]string {
	out := map[string]map[string]string{}
	for _, a := range DetectedIn(All()) {
		if !a.Wired() {
			continue
		}
		vals, set := a.Values(), map[string]string{}
		for _, f := range a.Fields {
			if v := vals[f.Key]; v != "" && !f.Own && (f.Key == "model" || f.Follows != "") {
				set[f.Key], _ = provider.MemberAccount(v)
			}
		}
		out[a.ID] = set
	}
	return out
}
