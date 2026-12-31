package gui

import (
	"fmt"

	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/uilang"
)

var trayZh = map[string]string{
	"Jan":                    "1月",
	"Checked %d min ago":     "%d 分钟前检查",
	"%s failed":              "%s 次失败",
	"%d answered on a retry": "%d 次重试成功",
	"%d calls unpriced":      "%d 次未计价",
	"%d excluded":            "已排除 %d 次",
	"tomorrow":               "明天",
	"in %dd":                 "%d 天后",
	"in %dh":                 "%d 小时后",
	"in %dm":                 "%d 分钟后",
	"%d tries":               "%d 次尝试",
	"%d ms":                  "%d 毫秒",
	"%.1f s":                 "%.1f 秒",
	"%d tok/s":               "%d token/秒",
	"Routing unavailable":    "暂时无法获取路由",
	"Upstream: %s":           "上游：%s",
	"%s via %s":              "%s（经 %s）",
	"%s is answering…":       "%s 正在回答…",
	"Canceled":               "已取消",
	"served %s":              "实际 %s",
	"routed %s":              "路由到 %s",
	"Checked just now":       "刚刚检查",
	"View providers":         "查看提供商",
	"Quick panel":            "快捷面板",
	"Retry":                  "重试",
	"No allowances to show":  "暂无可显示的额度",

	"Refreshing…":           "正在刷新…",
	"Refresh failed":        "刷新失败",
	"Refresh timed out":     "刷新超时",
	"Refresh %s separately": "请单独刷新 %s",

	"Disconnect all agents and remove the service, shortcuts, settings, keys and usage data. Delete the application separately.": "断开所有智能体，并移除服务、快捷方式、设置、密钥和用量数据。应用本身需另行删除。",
	"Restart Codex to use the restored settings.": "重启 Codex 后将使用恢复的设置。",

	"Couldn't open MegaPie in the browser": "无法在浏览器中打开 MegaPie",
	"Restart MegaPie":                      "重启 MegaPie",
	"Open MegaPie":                         "打开 MegaPie",
	"Version %s":                           "版本 %s",
	"Restart to Update":                    "重启以更新",
	"Restart to Update to %s":              "重启以更新到 %s",
	"Quit MegaPie":                         "退出 MegaPie",
	"Restart Now to Update":                "立即重启以更新",
	"Restart Now to Update (%d in flight)": "立即重启以更新（%d 个进行中）",
	// the gateway paused from the menu (gatewaypause.go)
	"Pause Gateway":  "暂停网关",
	"Resume Gateway": "恢复网关",
	// the tray icon's tooltip (trayusage.go; yi_time on Discord)
	"%s used":                             "已用 %s",
	"%s left":                             "剩余 %s",
	"resets in %s":                        "%s 后重置",
	"reset at %s, not read since":         "%s 已重置，之后还没读过",
	"%dd %dh":                             "%d 天 %d 小时",
	"%dh %dm":                             "%d 小时 %d 分",
	"%dm":                                 "%d 分钟",
	"as of %s":                            "截至 %s",
	"as of %s, not refreshed this time":   "截至 %s，本次未主动刷新",
	"as of %s, couldn't be read just now": "截至 %s，暂时无法获取最新额度",
	"Jan 2 15:04":                         "1月2日 15:04",
	"Today in MegaPie":                    "MegaPie 今日",
	"Last 7 days in MegaPie":              "MegaPie 近 7 天",
	"%d requests":                         "%d 个请求",
	"%d request":                          "%d 个请求",
	", %d with no known price":            "，其中 %d 个没有已知价格",
	"%s in":                               "输入 %s",
	"%s out":                              "输出 %s",
	"%s cached":                           "缓存 %s",
	"%s tokens (%s)":                      "%s token（%s）",
	"Today: no requests yet":              "今天：还没有请求",
	"Today: %s":                           "今天：%s",
	// the tooltip's warning (trayEgressTip)
	"Claude's way out to the internet is in %s, outside Anthropic's supported regions": "Claude 的网络出口在 %s，不在 Anthropic 支持的地区内",
	"Claude's way out to the internet is %s, outside the ways out you allowed":         "Claude 的网络出口在 %s，不在你允许的出口内",

	// a ticked card magpie reads no usage of (trayWithheld, plugins#1761)
	"MegaPie doesn't read its usage: reading it can get the account suspended": "MegaPie 不读取它的额度：读取可能导致账号被封",
	"MegaPie reads its usage only when you refresh it":                         "MegaPie 只在你刷新时读取它的额度",
}

// trayWords are the tray menu's and the tray icon's tooltip's
// translations by language.
var trayWords = map[string]map[string]string{"zh": trayZh}

// TrayText is a menu line in the language, English where it has none.
func TrayText(lang, key string, args ...any) string {
	if s, ok := trayWords[lang][key]; ok {
		key = s
	} else if lang != "en" && len(args) == 0 {
		key = pageWord(lang, key)
	}
	if len(args) == 0 {
		return key
	}
	return fmt.Sprintf(key, args...)
}

// TrayLabels are the tray menu's lines: open, pause (the gateway's, or
// its resume), version, restart and quit.
type TrayLabels struct{ Open, Pause, Version, Restart, Quit string }

// TrayMenuLabels are the lines in the language; update is the version
// waiting for a restart, if there is one; paused, the gateway is.
func TrayMenuLabels(lang, version, update string, paused bool) TrayLabels {
	l := TrayLabels{
		Open:    TrayText(lang, "Open MegaPie"),
		Pause:   TrayText(lang, "Pause Gateway"),
		Version: TrayText(lang, "Version %s", version),
		// no update waiting: magpie restarts as it is (restart.go)
		Restart: TrayText(lang, "Restart MegaPie"),
		Quit:    TrayText(lang, "Quit MegaPie"),
	}
	if update != "" {
		l.Restart = TrayText(lang, "Restart to Update to %s", update)
	}
	if paused {
		l.Pause = TrayText(lang, "Resume Gateway")
	}
	return l
}

// trayRestartNow is the restart item while a restart waits for the
// gateway (#577): a click restarts at once, cutting short what b has in
// flight.
func trayRestartNow(lang string, b gateway.Busy) string {
	if n := b.Requests + b.Tools; n > 0 {
		return TrayText(lang, "Restart Now to Update (%d in flight)", n)
	}
	return TrayText(lang, "Restart Now to Update")
}

func TrayLanguage(pref string) string { return uilang.Pick(pref, systemLangOnce) }
