package cli

import "testing"

func TestNoAccountCheckin(t *testing.T) {
	if err := accountsCmd([]string{"accounts", "checkin"}); err == nil {
		t.Fatal("accounts checkin still supported")
	}
}
