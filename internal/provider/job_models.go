package provider

import (
	"fmt"
	"slices"
	"strings"

	"github.com/yetone/magpie/internal/ident"
	"github.com/yetone/magpie/internal/settings"
)

type jobModel struct {
	// agent is the id of the agent whose job it is, "" for magpie's own:
	// its pick counts only while the agent is here (AgentHere), as no page
	// shows it otherwise
	agent string
	// says is the agent's name, where the label doesn't have it already
	says string
	// label is the setting as the page names it, an i18n key
	label string
	// in is the page the setting is on, JobPick.In
	in []string
	at func(*settings.Settings) *string
}

// The pages the settings are on (JobPick.In).
var (
	// inAgents is where an agent's own are
	inAgents = []string{"Agents"}
)

// jobModels is every setting that names a model by its id. A provider's
// rename and a model's new id move them (mapJobModels), and a routing
// group one of them names, or its model's provider, isn't removed under it
// (InUse): one list, so a setting added to it is in all three.
// internal/agent's TestJobModelLabels holds an agent's name and label to
// the ones its card has.
var jobModels = []jobModel{
	{agent: "agy", says: "Antigravity CLI", label: "subagent model", in: inAgents, at: func(s *settings.Settings) *string { return &s.AgySubagentModel }},
	{agent: "claude-desktop", says: "Claude Desktop", label: "subagent model", in: inAgents, at: func(s *settings.Settings) *string { return &s.DesktopSubagentModel }},
	{agent: "dsh", says: "DeepSeek Harness", label: "compaction model", in: inAgents, at: func(s *settings.Settings) *string { return &s.DshCompactModel }},
}

// JobPick is a job and the model the user picked for it, in the words the
// page has for the setting.
type JobPick struct {
	// Agent is the name of the agent whose job it is, "" for magpie's own
	// and where Label has the name
	Agent string `json:"agent,omitempty"`
	// Label is what the page calls the setting (an i18n key)
	Label string `json:"label"`
	// In is the page the setting is on, as the way there reads: Settings,
	// Models (i18n keys)
	In []string `json:"in,omitempty"`
	// Ref is the model, as it was written
	Ref string `json:"-"`
	// agent is jobModel's
	agent string
}

// String is the setting and the way to it: Settings › Models › Image
// recognition.
func (p JobPick) String() string {
	name := p.Label
	if p.Agent != "" {
		name = p.Agent + " " + name
	}
	return strings.Join(append(slices.Clone(p.In), name), " › ")
}

// AgentHere, set by internal/agent, says whether an agent of that id is on
// this computer.
var AgentHere func(id string) bool

// jobPicks is every job with a model picked for it, the settings' in the
// order of jobModels. A file that can't be read is an error: what it names
// is unknown then, not nothing.
func jobPicks() ([]JobPick, error) {
	s, err := settings.LoadChecked()
	if err != nil {
		return nil, err
	}
	var out []JobPick
	for _, j := range jobModels {
		if ref := *j.at(&s); ref != "" {
			out = append(out, JobPick{Agent: j.says, Label: j.label, In: j.in, Ref: ref, agent: j.agent})
		}
	}
	return out, nil
}

// InUse is why a routing group or a provider can't be removed: a job is on
// it, or on one of its models, and would be left naming what is gone
// (QingLong-C, #11568; #11601). What the job goes to instead is the user's
// to say, so it stays until they have.
type InUse struct{ Of []Used }

// Used is a routing group or a provider, and the jobs on it.
type Used struct {
	ID     string    `json:"id"`
	Name   string    `json:"name"`
	Places []JobPick `json:"places"`
}

func (e *InUse) Error() string {
	var out []string
	for _, u := range e.Of {
		var at []string
		for _, p := range u.Places {
			at = append(at, p.String())
		}
		out = append(out, fmt.Sprintf("%s is used by %s: pick another model there first", u.Name, strings.Join(at, ", ")))
	}
	return strings.Join(out, "; ")
}

// jobsOn is every job whose model is one of a thing's, by the id of the
// thing that of answers for the model ("" for none asked about).
func jobsOn(of func(ref string) string) (map[string][]JobPick, error) {
	picks, err := jobPicks()
	if err != nil {
		return nil, fmt.Errorf("can't tell whether a setting is on it: %w", err)
	}
	at := map[string][]JobPick{}
	for _, p := range picks {
		id := of(ident.Trim(strings.TrimSpace(p.Ref)))
		if id == "" || p.agent != "" && AgentHere != nil && !AgentHere(p.agent) {
			continue
		}
		at[id] = append(at[id], p)
	}
	return at, nil
}

// providerInUse is an *InUse when a job is on a model of provider id's, by
// the id it has or one it had before; nil when none is, or there is no
// such provider.
func providerInUse(id string) error {
	all := sharedAll()
	i := slices.IndexFunc(all, func(p Provider) bool { return p.ID == id })
	if i < 0 {
		return nil
	}
	at, err := jobsOn(func(ref string) string {
		// a Remote magpie that is this magpie goes with the picks written
		// through it, and so does the provider they reach
		for _, r := range []string{ref, ThroughSelf(ref)} {
			pid, _, ok := strings.Cut(r, "/")
			if ok && pid+"/" != GroupPrefix && pid+"/" != AutoPrefix {
				if p := lookIn(all, pid); p != nil && p.ID == id {
					return id
				}
			}
		}
		return ""
	})
	if err != nil || len(at[id]) == 0 {
		return err
	}
	return &InUse{Of: []Used{{ID: id, Name: all[i].Name, Places: at[id]}}}
}
