// Keep the native dictionaries intact, including bookmarks and custom tiles.
// Dock item format: https://developer.apple.com/documentation/devicemanagement/dock
ObjC.import("AppKit");

function updateDock(dock, launcher, action, path, name, id, original) {
  const key = "persistent-apps", owner = "MegaPieDockGUID";
  const saved = ObjC.unwrap(launcher.stringForKey(owner));
  if (saved === "manual" || (action === "remove" && !saved)) return false;
  const apps = dock.arrayForKey(key);
  if (!apps || apps.isNil()) throw Error("Cannot read Dock applications");
  const url = ObjC.unwrap($.NSURL.fileURLWithPathIsDirectory(path, true).absoluteString);
  const target = url.replace(/\/$/, "");
  const used = new Set();
  let after = Number(apps.count), existing = false, ours = -1;
  for (let i = 0; i < Number(apps.count); i++) {
    const item = apps.objectAtIndex(i);
    const guid = String(ObjC.unwrap(item.objectForKey("GUID")));
    used.add(guid);
    const data = item.objectForKey("tile-data");
    if (data.isNil()) continue;
    const bundle = ObjC.unwrap(data.objectForKey("bundle-identifier"));
    const file = data.objectForKey("file-data");
    const location = file.isNil() ? "" : String(ObjC.unwrap(file.objectForKey("_CFURLString"))).replace(/\/$/, "");
    if (bundle === original || location === "file:///Applications/Claude.app") after = i + 1;
    const samePath = location === target || location === path;
    if (bundle === id || samePath) existing = true;
    if (saved === guid && samePath && (!bundle || bundle === id)) ours = i;
  }
  if (saved && ours >= 0 && action === "pin") return false;
  const changed = apps.mutableCopy;
  let mark = "";
  if ((saved && ours < 0) || (!saved && existing)) {
    // A user's pin, or an automatic pin the user removed or replaced.
    mark = "manual";
  } else if (action === "pin") {
    let guid;
    do { guid = 1 + Math.floor(Math.random() * 2147483646); } while (used.has(String(guid)));
    const tile = $({ "GUID": guid, "tile-type": "file-tile", "tile-data": {
      "bundle-identifier": id, "file-label": name, "file-type": 41,
      "file-data": { "_CFURLString": url, "_CFURLStringType": 15 }
    } });
    changed.insertObjectAtIndex(tile, after);
    mark = String(guid);
  } else {
    changed.removeObjectAtIndex(ours);
  }
  if (mark !== "manual") {
    if (dock.objectIsForcedForKey(key) || !apps.isEqualToArray(dock.arrayForKey(key))) throw Error("Dock applications are managed or changed");
    dock.setObjectForKey(changed, key);
    if (!dock.synchronize) throw Error("Could not save Dock applications");
  }
  if (mark) launcher.setObjectForKey($(mark), owner);
  else launcher.removeObjectForKey(owner);
  if (!launcher.synchronize) throw Error("Could not save Dock pin ownership");
  return mark !== "manual";
}

function run(args) {
  const [action, path, name, id, original] = args;
  if (args.length !== 5 || (action !== "pin" && action !== "remove")) throw Error("Invalid Dock operation");
  const domain = "com.apple.dock";
  const prefs = $.NSUserDefaults.alloc.initWithSuiteName(domain);
  const launcher = $.NSUserDefaults.alloc.initWithSuiteName(id);
  if (updateDock(prefs, launcher, action, path, name, id, original)) {
    const dock = $.NSRunningApplication.runningApplicationsWithBundleIdentifier(domain).firstObject;
    if (!dock.isNil() && !dock.terminate) throw Error("Could not refresh the Dock");
  }
}
