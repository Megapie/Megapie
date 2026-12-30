//go:build !nogui

package tray

import (
	"context"
	"strings"

	"github.com/egoist/mygo"
	"github.com/yetone/magpie/internal/uninstall"
)

func (h *host) askUninstall() {
	h.HidePanel()
	response, err := mygo.Dialog.Message(mygo.MessageOptions{
		Type: mygo.MessageWarning, Title: "MegaPie", Message: word("Uninstall MegaPie?"),
		Detail:  word("Disconnect all agents and remove the service, shortcuts, settings, keys and usage data. Delete the application separately."),
		Buttons: []string{word("Cancel"), word("Uninstall")}, DestructiveButtons: []int{1},
	})
	if err != nil {
		mygo.Dialog.Error("MegaPie", err.Error())
		return
	}
	if response.Button != 1 {
		return
	}
	report := uninstall.KeepData(context.Background())
	if report.Failed() {
		mygo.Dialog.Error("MegaPie", strings.Join(report.Says(), "\n"))
		return
	}
	if report.CodexApp {
		result, err := mygo.Dialog.Message(mygo.MessageOptions{Title: "MegaPie", Message: word("Restart Codex to use the restored settings."), Buttons: []string{word("Cancel"), word("Quit MegaPie")}})
		if err != nil {
			mygo.Dialog.Error("MegaPie", err.Error())
			return
		}
		if result.Button != 1 {
			return
		}
	}
	if err := uninstall.DataAfterExit(); err != nil {
		mygo.Dialog.Error("MegaPie", err.Error())
		return
	}
	h.Quit()
}
