package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/yetone/magpie/internal/appdir"
	"github.com/yetone/magpie/internal/codexrelay"
	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/oldname"
	fmt "github.com/yetone/magpie/internal/termsafe/termfmt"
	"github.com/yetone/magpie/internal/update"
)

// magpie data: where magpie keeps its files, and moving them to another
// disk (CHENGJIAHEGOXIS and buhaodeshiyehao on X; appdir/move.go). A move
// is made at once when no magpie serves the gateway, and otherwise at the
// next start of the app, which Settings › Sync's Data folder restarts
// it for.
func dataCmd(args []string) error {
	if len(args) == 0 || args[0] == "where" {
		p := appdir.Where()
		fmt.Println("files:", p.Config)
		if p.ConfigAt != "" {
			fmt.Println("       →", p.ConfigAt)
		}
		fmt.Println("cache:", p.Cache)
		if p.CacheAt != "" {
			fmt.Println("       →", p.CacheAt)
		}
		if p.Portable {
			fmt.Println("portable: they move with MegaPie's data folder")
		}
		switch p.Pending {
		case "":
		case "home":
			fmt.Println("moving back to the default folders when MegaPie next starts")
		default:
			fmt.Println("moving to", p.Pending, "when MegaPie next starts")
		}
		if p.Error != "" {
			fmt.Println("the last move wasn't made:", p.Error)
		}
		return appdir.Unreachable()
	}
	switch args[0] {
	case "move":
		if len(args) != 2 || strings.HasPrefix(args[1], "-") && args[1] != "--home" {
			return errors.New("usage: megapie data move <folder> | --home")
		}
		dir := args[1]
		if dir == "--home" {
			dir = ""
		} else if a, err := filepath.Abs(dir); err == nil {
			dir = a
		}
		if gatewayUp() {
			root, err := appdir.AskMove(dir)
			if err != nil {
				return err
			}
			fmt.Printf("MegaPie is running: its files move to %s when it next starts (quit it and open it again)\n", homeOr(root))
			return nil
		}
		root, err := appdir.Target(dir)
		if err != nil {
			return err
		}
		appdir.CancelMove()
		if err := appdir.Move(root); err != nil {
			return err
		}
		fmt.Println(green.Render("●"), "MegaPie's files are in", homeOr(root), "now")
		return nil
	case "rename":
		if oldname.Look() == nil {
			if old := appdir.Apart(); old != "" {
				return fmt.Errorf("%s and %s both have files, so neither was touched: MegaPie uses %[2]s. To use what is in the other, quit MegaPie, move %[2]s away and run this again", old, appdir.Config())
			}
			fmt.Println("nothing is left under the old name: MegaPie's files are in", appdir.Config())
			return nil
		}
		if gatewayUp() {
			if err := oldname.Ask(); err != nil {
				return err
			}
			fmt.Println("MegaPie is running: it moves off the old name when it next starts (quit it and open it again)")
			return nil
		}
		if err := oldname.Ask(); err != nil {
			return err
		}
		if err := oldname.Folders(); err != nil {
			return err
		}
		oldname.Agents()
		oldname.Sessions()
		if m := oldname.Unseen(); m != nil {
			for _, p := range m.Folders {
				fmt.Println(green.Render("●"), p)
				if p == appdir.Config() {
					fmt.Println("  what MegaPie doesn't have is left out; each file as it was is kept beside the new one, as *" + appdir.Before)
					if oldname.Recordings() {
						fmt.Println("  conversations Magpie recorded stay in " + filepath.Join(p, oldname.RecordingsFolder) + ": MegaPie doesn't show or delete them")
					}
				}
			}
			if len(m.Agents) > 0 {
				fmt.Println(green.Render("●"), "agents:", strings.Join(m.Agents, ", "))
			}
			if m.Sessions > 0 {
				fmt.Println(green.Render("●"), "sessions:", m.Sessions)
			}
			if m.Left > 0 || len(m.Waiting) > 0 {
				fmt.Println(amber.Render("!"), "in use, tried again when MegaPie next starts:", strings.Join(append(m.Waiting, fmt.Sprint(m.Left, " sessions")), ", "))
			}
		}
		return oldname.See()
	case "cancel":
		return errors.Join(appdir.CancelMove(), appdir.CancelRename())
	case "-h", "--help", "help":
		fmt.Print(dataUsage)
		return nil
	}
	return fmt.Errorf("unknown data command %q\n%s", args[0], dataUsage)
}

const dataUsage = `megapie data                     where MegaPie keeps its files and its cache
megapie data move <folder>       move them into <folder>/megapie (another disk), leaving a link where they were
megapie data move --home         move them back
megapie data rename              move what is still under the name magpie (folders, agents' configs and
                                 sessions) to megapie, leaving links at the folders' old paths. What
                                 MegaPie doesn't have (masking, client certificates, disabled models,
                                 groups with rules) is left out, each file as it was kept beside it
megapie data cancel              forget a move or rename asked for while MegaPie was running
`

func homeOr(root string) string {
	if root == "" {
		return appdir.Where().Config
	}
	return root
}

// gatewayUp says whether a magpie serves the gateway: one running holds
// files in the folders a move would take away.
var gatewayUp = func() bool {
	codexrelay.Leave() // what a quitting magpie left at the port lets go of it
	return gateway.ServedAt(gateway.ClientURL()).Running
}

// movePending makes the move Settings asked for, as the app starts again
// for it: after the magpie it replaces has exited, and before anything is
// read or written. With another magpie still serving the gateway (magpie
// serve, a launch agent) the move waits for a start without one.
func movePending() {
	if !appdir.MoveAsked() {
		return
	}
	update.AwaitPredecessor()
	if gatewayUp() {
		fmt.Fprintln(os.Stderr, "MegaPie: its folders move when no other MegaPie is running")
		return
	}
	if _, err := appdir.MovePending(); err != nil {
		fmt.Fprintln(os.Stderr, "MegaPie: its folders weren't moved:", err)
	}
}

// renamePending is movePending for the folders' name (appdir.AskRename).
func renamePending() {
	if !appdir.RenameAsked() {
		return
	}
	update.AwaitPredecessor()
	if gatewayUp() {
		fmt.Fprintln(os.Stderr, "MegaPie: what is left of the old name moves when no other MegaPie is running")
		return
	}
	if err := oldname.Folders(); err != nil {
		fmt.Fprintln(os.Stderr, "MegaPie: its folders weren't renamed:", err)
	}
}

// unreachableStop ends magpie when its folders were moved to a disk that
// isn't connected, saying so in a box for the app, which has no terminal.
// magpie data still answers, to say where they are.
func unreachableStop(args []string) {
	err := appdir.Unreachable()
	if err == nil || len(args) > 0 && args[0] == "data" {
		return
	}
	fmt.Fprintln(os.Stderr, "MegaPie:", err)
	if hasGUI && (len(args) == 0 || servesPages(args) && args[0] != "serve" && args[0] != "web") {
		alert("magpie", err.Error())
	}
	os.Exit(1)
}
