//go:build !nogui

package tray

import (
	"errors"
	"fmt"
	"strings"

	"github.com/yetone/magpie/internal/appdir"
	"github.com/yetone/magpie/internal/update"
)

// The Windows app opened from Downloads installs itself (update.Settle),
// and the first time it asks where, in a dialog of Windows' own
// (installdir_windows.go): the folder, Install, Change… and Cancel, as an
// installer's folder page has them (feng_21795_78266 on Discord).

// installWords are the dialog's words in one language: its title, the
// question, the two buttons, the folder picker's title, and what is said
// when the folder can't be used: one only an administrator can write
// to, one downloads land in, one that is another account's of this
// computer, and any other failure; and, under it all,
// that the download it was started from can be deleted once installed
// (keep): the install copies it and leaves it where it is
// (@jiangshangmuyun on X found "the original is still there").
type installWords struct {
	title, ask, install, change, pick string
	admin, downloads, others, failed  string
	keep                              string
}

var installText = map[string]installWords{
	"en": {
		title: "MegaPie", ask: "Install MegaPie in this folder?", install: "Install", change: "Change…",
		pick:      "Choose where to install MegaPie",
		admin:     "Only an administrator can write to %s. MegaPie is installed for you alone and updates itself, so choose a folder of your own.",
		downloads: "Downloads land in %s. Choose another folder.",
		others:    "Another account on this computer can change what is in %s. Choose another folder.",
		failed:    "MegaPie can't be installed in %s: %v",
		keep:      "Once MegaPie is installed, you can delete %s.",
	},
	"zh": {
		title: "MegaPie", ask: "把 MegaPie 安装到这个文件夹？", install: "安装", change: "更改…",
		pick:      "选择 MegaPie 的安装位置",
		admin:     "只有管理员才能写入 %s。MegaPie 只为你安装，并会自己更新，请选择一个你自己的文件夹。",
		downloads: "%s 是下载存放的地方，请选择另一个文件夹。",
		others:    "这台电脑上的另一个账户可以更改 %s 里的内容，请选择另一个文件夹。",
		failed:    "MegaPie 无法安装到 %s：%v",
		keep:      "安装完成后，可以删除 %s。",
	},
}

// installWordsFor is the dialog's words in lang (trayLang's), English
// where it has none.
func installWordsFor(lang string) installWords {
	if w, ok := installText[lang]; ok {
		return w
	}
	return installText["en"]
}

// footer says that exe, the download the dialog was opened from, can be
// deleted once magpie is installed; "" when exe isn't known.
func (w installWords) footer(exe string) string {
	if exe == "" {
		return ""
	}
	return fmt.Sprintf(w.keep, exe)
}

// refusal is what the dialog says about dir, which check refused with err.
func (w installWords) refusal(dir string, err error) string {
	switch {
	case errors.Is(err, update.ErrNeedsAdmin):
		return fmt.Sprintf(w.admin, dir)
	case errors.Is(err, update.ErrDownloadFolder):
		return fmt.Sprintf(w.downloads, dir)
	case errors.Is(err, appdir.ErrOthersFolder):
		return fmt.Sprintf(w.others, dir)
	}
	return fmt.Sprintf(w.failed, dir, err)
}

// unanswerable says why the install question would go unanswered, ""
// when someone can answer it: ci is the CI variable every CI service
// sets (GitHub's, GitLab's, Azure's: true or 1), visible whether the
// desktop is one a person sees (installdir_windows.go).
func unanswerable(ci string, visible bool) string {
	switch strings.ToLower(strings.TrimSpace(ci)) {
	case "", "0", "false", "no":
	default:
		return "CI=" + ci
	}
	if !visible {
		return "no one sees this desktop"
	}
	return ""
}
