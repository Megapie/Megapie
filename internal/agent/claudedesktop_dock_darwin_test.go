package agent

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Exercise the same Foundation objects as the Dock without writing any
// preferences or asking the user's Dock to restart.
func TestClaudeMegaPieDockTiles(t *testing.T) {
	const fixture = `
function run() {
  function check(condition, message) {
    if (!condition) throw Error(message);
  }
  function store() {
    const values = $.NSMutableDictionary.alloc.init;
    return {
      arrayForKey(k) { return values.objectForKey(k); },
      stringForKey(k) { return values.objectForKey(k); },
      objectIsForcedForKey(k) { return false; },
      setObjectForKey(v, k) { values.setObjectForKey(v, k); },
      removeObjectForKey(k) { values.removeObjectForKey(k); },
      synchronize: true
    };
  }
  const key = "persistent-apps", name = "Claude MegaPie", path = "/Users/名字/Applications/Claude MegaPie.app";
  const url = "file:///Users/%E5%90%8D%E5%AD%97/Applications/Claude%20MegaPie.app/";
  const id = "ai.usemagpie.claude-desktop", original = "com.anthropic.claudefordesktop";
  const originalTile = {GUID: 22, "tile-type": "file-tile", "tile-data": {"bundle-identifier": original}};
  const spacer = {GUID: 23, "tile-type": "spacer-tile"};
  const userPin = {GUID: 24, "tile-type": "file-tile", "tile-data": {"file-data": {"_CFURLString": url}}};
  const start = $([originalTile, spacer]);
  const dock = store();
  let owner = store();
  const change = (action) => updateDock(dock, owner, action, path, name, id, original);
  const apps = () => dock.arrayForKey(key);
  dock.setObjectForKey(start, key);
  check(change("pin"), "no new tile");
  const all = ObjC.deepUnwrap(apps()), tile = all[1]["tile-data"];
  check(all.length === 3 && all[0].GUID === 22 && all[2].GUID === 23, "wrong neighbor");
  check(tile["file-label"] === name && tile["bundle-identifier"] === id && tile["file-data"]["_CFURLString"] === url, "wrong app");
  check(!change("pin"), "duplicate");
  check(change("remove") && apps().isEqualToArray(start), "did not restore other tiles");
  check(change("pin"), "explicit reconnect");
  dock.setObjectForKey(start, key);
  check(!change("pin") && !change("remove") && !change("pin") && apps().isEqualToArray(start), "manual removal ignored");
  owner = store();
  userPin["tile-data"]["file-data"]["_CFURLString"] = url.slice(0, -1);
  const manual = $([userPin, spacer, originalTile]);
  dock.setObjectForKey(manual, key);
  check(!change("pin") && !change("remove") && apps().isEqualToArray(manual), "changed a manual pin");
  owner = store();
  dock.setObjectForKey($([spacer]), key);
  check(change("pin") && ObjC.deepUnwrap(apps())[1]["tile-data"]["file-label"] === name, "no original");
  dock.setObjectForKey(manual, key);
  check(!change("remove") && apps().isEqualToArray(manual), "removed user replacement");
  owner = store();
  dock.setObjectForKey(start, key);
  dock.objectIsForcedForKey = () => true;
  let refused = false;
  try { change("pin"); } catch (e) { refused = String(e).includes("managed"); }
  check(refused && apps().isEqualToArray(start), "wrote managed Dock");
  return "ok";
}`
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/osascript", "-l", "JavaScript", "-")
	logic, _, ok := strings.Cut(desktopDockScript, "function run(")
	if !ok {
		t.Fatal("missing Dock script")
	}
	cmd.Stdin = strings.NewReader(logic + fixture)
	if out, err := cmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "ok" {
		t.Fatalf("%v: %s", err, out)
	}
}
