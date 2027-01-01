// Package sections shares the Library switches with the gateway and the
// short-lived CLI processes which do not start a window or plugin host.
package sections

import (
	"errors"
	"os"
	"strings"

	"github.com/yetone/magpie/internal/filememo"
	"github.com/yetone/magpie/internal/pluginrt"
	"gopkg.in/yaml.v3"
)

type State struct {
	Enabled  bool
	Disabled string
}

func From(c pluginrt.Composed) State {
	off, _ := c.Config["disabled"].(string)
	return State{c.Enabled, off}
}

// Current is how the switches stand; nothing is on while they can't be read.
func Current() State {
	s, _ := Read()
	return s
}

// Read is Current for what a closed section is taken back by: switches that
// can't be read are unknown, not closed.
func Read() (State, error) {
	s, err := filememo.ReadNow("library switches", pluginrt.Path(), func(b []byte) (State, error) {
		var f pluginrt.File
		if err := yaml.Unmarshal(b, &f); err != nil {
			return State{}, err
		}
		return From(pluginrt.Compose([]pluginrt.Manifest{{ID: "library"}}, f)[0]), nil
	})
	if errors.Is(err, os.ErrNotExist) {
		return State{Enabled: true}, nil
	}
	return s, err
}

func Retired(part string) bool {
	switch part {
	case "memory", "hooks", "env", "subagents", "commands", "rules", "rtk", "bili", "ctxmode", "pi", "omp":
		return true
	}
	return false
}

func (s State) Allows(part string) bool {
	if !s.Enabled || Retired(part) {
		return false
	}
	if part != "" && s.Disabled != "" {
		for id := range strings.SplitSeq(s.Disabled, ",") {
			if strings.TrimSpace(id) == part {
				return false
			}
		}
	}
	return true
}

func On(part string) bool { return Current().Allows(part) }
