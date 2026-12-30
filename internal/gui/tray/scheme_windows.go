package tray

import (
	"errors"
	"os"

	"golang.org/x/sys/windows/registry"

	"github.com/yetone/magpie/internal/applink"
)

// registerScheme makes megapie:// and magpie:// links open this executable. There is no
// installer to do it, so every start points the per-user handler here.
func registerScheme() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	for _, s := range applink.Schemes() {
		err = errors.Join(err, registerHandler(`Software\Classes\`+s, exe))
	}
	return err
}

func registerHandler(key, exe string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, key, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	_ = k.SetStringValue("", "URL:MegaPie")
	_ = k.SetStringValue("URL Protocol", "")
	icon, _, err := registry.CreateKey(k, `DefaultIcon`, registry.SET_VALUE)
	if err == nil {
		_ = icon.SetStringValue("", `"`+exe+`",0`)
		icon.Close()
	}
	cmd, _, err := registry.CreateKey(k, `shell\open\command`, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer cmd.Close()
	return cmd.SetStringValue("", `"`+exe+`" "%1"`)
}
