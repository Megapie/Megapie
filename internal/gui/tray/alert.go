//go:build !nogui

package tray

import (
	"context"
	"log"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/gui"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

func (h *host) watchAlerts() {
	go gui.KeepReaching(func(ctx context.Context) {
		provider.WatchSignIns(ctx, func(a provider.SignInAlert) {
			title, body := signInText(gui.TrayLanguage(settings.Shared().Lang), a, time.Now())
			title, body = gateway.NotifyWords(title, body)
			id := signInKind(a.Provider)
			n := mygo.NewNotification(mygo.NotificationOptions{ID: id, Title: title, Body: body})
			n.OnClick(func() { h.ShowMain(signInView(strings.TrimPrefix(id, signInNotice))) })
			if err := n.Show(); err != nil {
				log.Println("notification:", err)
				if runtime.GOOS == "windows" {
					if err := gateway.ShowDesktopOSNotification(title, body); err != nil {
						log.Print(err)
					}
				}
			}
		})
	})
}
