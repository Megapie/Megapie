package settings

import (
	"encoding/json"
	"os"
	"testing"
)

func TestReplyModelIgnoresLegacyField(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := os.MkdirAll(Dir(), 0o755); err != nil {
		t.Fatal(err)
	}
	file := func() map[string]any {
		t.Helper()
		b, err := os.ReadFile(Path())
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	for _, c := range []struct {
		file string
		want string
	}{
		{`{"memberModel":true}`, ""},
		{`{"memberModel":false}`, ""},
		{`{}`, ""},
		// replyModel, once set, is the user's choice whatever memberModel says
		{`{"replyModel":"vendor","memberModel":true}`, ReplyVendor},
		{`{"replyModel":"asked","memberModel":true}`, ""},
		{`{"replyModel":"member"}`, ReplyMember},
	} {
		if err := os.WriteFile(Path(), []byte(c.file), 0o644); err != nil {
			t.Fatal(err)
		}
		if s := Load(); s.ReplyModel != c.want {
			t.Errorf("%s reads as replyModel %q, want %q", c.file, s.ReplyModel, c.want)
		}
		if s := Shared(); s.ReplyModel != c.want {
			t.Errorf("%s is shared as replyModel %q, want %q", c.file, s.ReplyModel, c.want)
		}
	}

	for _, c := range []struct{ reply, want string }{{ReplyMember, ReplyMember}, {ReplyVendor, ReplyVendor}, {ReplyAsked, ""}, {"", ""}} {
		if err := Save(Settings{ReplyModel: c.reply}); err != nil {
			t.Fatal(err)
		}
		m := file()
		if got, _ := m["replyModel"].(string); got != c.want {
			t.Errorf("%q saved as %q, want %q", c.reply, got, c.want)
		}
		if _, ok := m["memberModel"]; ok {
			t.Error("saved obsolete memberModel")
		}
	}

	if err := Save(Settings{ReplyModel: ReplyVendor}); err != nil {
		t.Fatal(err)
	}
	if err := Save(Settings{ReplyModel: "Vendor's"}); err == nil {
		t.Error("a reply model name of no known kind was saved")
	}
	if s := Load(); s.ReplyModel != ReplyVendor {
		t.Errorf("a refused value changed replyModel to %q", s.ReplyModel)
	}
}
