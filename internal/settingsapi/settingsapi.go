// Package settingsapi is what the Settings page's save writes: the fields
// POST /api/settings takes from the page, how a value is checked, and the
// save itself. The window's handler and `magpie settings` both save through
// Apply, so a value the CLI sets is checked and kept exactly as one the
// page sets (#4745).
package settingsapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/yetone/magpie/internal/settings"
)

// Keys are the settings POST /api/settings saves from what it is sent, by
// their JSON names, in the order `magpie settings list` shows them. Every
// other field of settings.Settings is carried from the file (Merge), set
// by a route of its own or kept by settings.Save. TestKeysAreWhatTheSaveWrites
// fails when a field the save writes is missing here, or one here isn't
// written.
var Keys = []string{
	// Appearance
	"theme", "contrast", "colorblind", "reduceMotion", "noBird", "lang", "uiFont", "codeFont",
	// the tray and this computer
	"tray", "trayNoActivity", "keepAwake", "keepAwakeDisplay",
	"signInLinkOnly", "quitNoAsk",
	// the menu bar's allowance cards
	"trayUsages", "trayUsage", "trayNoLogos", "trayNoBird", "trayNoNumber", "trayNoCost", "trayWindows",
	// usage
	"currency", "chineseUnits", "cardHide", "cardColumns",
	// network
	"proxy", "pluginProxy",
	// privacy
	"skillCheckOff", "directContext",
	"claudeWarmup", "claudeWarmAt", "claudeWarmAts",
	// models
	"replyModel", "conciseOutput", "noLoopGuard", "claudeLeanPrompt", "claudeNoExtraUsage", "claudeRegionHold", "claudeWaysOut", "claudePrintMode", "refusalRetries", "retryAfterCap", "keepHeldAfter", "retryCount", "retryCodes", "passCodes",
}

// Choices are the values a setting with a closed set takes, for
// `magpie settings list` to name: settings' own lists, which settings.Save
// checks a saved value against (a value outside them is refused there,
// from the window as from the CLI). A setting's "" is its default.
var Choices = map[string][]string{
	"theme":    settings.Themes,
	"contrast": {"", settings.ContrastMore, settings.ContrastNormal},
	"lang":     settings.Langs,
	"tray":     settings.Trays,
	"currency": settings.Currencies,

	"claudeWarmup": {"off", "all"},
	"cardColumns":  {"0", "1", "2", "3", "4"},
	"replyModel":   settings.ReplyModels,
}

// Field is the struct field of settings.Settings saved under the JSON name
// key, and whether there is one.
func Field(key string) (reflect.StructField, bool) {
	t := reflect.TypeFor[settings.Settings]()
	for i := range t.NumField() {
		f := t.Field(i)
		if name, _, _ := strings.Cut(f.Tag.Get("json"), ","); name == key {
			return f, true
		}
	}
	return reflect.StructField{}, false
}

// Value is key's value in s, as it is saved.
func Value(s settings.Settings, key string) (any, bool) {
	f, ok := Field(key)
	if !ok {
		return nil, false
	}
	return reflect.ValueOf(s).FieldByIndex(f.Index).Interface(), true
}

// Known says whether key is one Apply saves.
func Known(key string) bool { return slices.Contains(Keys, key) }

// Body is what the Settings page sends to set key to value (its JSON) and
// leave everything else as cur has it: cur whole, with key sent even when
// it is a zero value, which a field omitted would not be (an omitted
// noBird is "keep", false is "show the bird").
func Body(cur settings.Settings, key string, value json.RawMessage) ([]byte, error) {
	if !Known(key) {
		return nil, fmt.Errorf("unknown setting %q", key)
	}
	b, err := json.Marshal(cur)
	if err != nil {
		return nil, err
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	m[key] = value
	return json.Marshal(m)
}

// Apply is POST /api/settings: body read over the settings saved now
// (Merge), checked and saved. It returns what was saved and what was there
// before, for the caller's reactions to a change (fonts,
// tray menu and alerts). web is a page served to a browser, whose fonts are
// another computer's and never saved.
func Apply(body []byte, web bool) (in, cur settings.Settings, err error) {
	// Unreadable settings are never carried as the defaults (an empty
	// allow list, every address let in): Save would refuse them too.
	cur, err = settings.LoadChecked()
	if err != nil {
		return in, cur, err
	}
	in, err = Merge(body, cur, web)
	if err != nil {
		return in, cur, err
	}
	if err := settings.Save(in); err != nil {
		return in, cur, err
	}
	return in, cur, nil
}

// Merge is the settings body sets over cur: the page's own choices from
// body, and everything else as cur has it. It writes nothing.
func Merge(body []byte, cur settings.Settings, web bool) (settings.Settings, error) {
	var in settings.Settings
	dec := json.NewDecoder(bytes.NewReader(body))
	var raw json.RawMessage
	if err := dec.Decode(&raw); err != nil {
		return in, err
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return in, err
	}
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &fields)
	// the Settings page sends its own choices; how the agents are
	// arranged is the Agents page's, and the window's size its own; both stay as they are.
	// Older pages do not send fonts. An explicit null restores the
	// default, while an omitted field (or a browser save) preserves it.
	if _, sent := fields["uiFont"]; !sent || web {
		in.UIFont = cur.UIFont
	}
	if _, sent := fields["codeFont"]; !sent || web {
		in.CodeFont = cur.CodeFont
	}
	// and pages from before it do not send how often a refusal is asked
	// again, which null sets back to every one left
	if _, sent := fields["refusalRetries"]; !sent {
		in.RefusalRetries = cur.RefusalRetries
	}
	// nor the longest wait an agent is told (#5371)
	if _, sent := fields["retryAfterCap"]; !sent {
		in.RetryAfterCap = cur.RetryAfterCap
	}
	// nor how long a held stream waits before its 200 (#1421)
	if _, sent := fields["keepHeldAfter"]; !sent {
		in.KeepHeldAfter = cur.KeepHeldAfter
	}
	// nor how often a failed request is asked again, nor the codes that
	// are or go straight to the agent (#10287)
	if _, sent := fields["retryCount"]; !sent {
		in.RetryCount = cur.RetryCount
	}
	if _, sent := fields["retryCodes"]; !sent {
		in.RetryCodes = cur.RetryCodes
	}
	if _, sent := fields["passCodes"]; !sent {
		in.PassCodes = cur.PassCodes
	}
	// nor whether replies ask for a shorter final answer, drawn by the
	// gateway's settings script (#8530)
	if _, sent := fields["conciseOutput"]; !sent {
		in.ConciseOutput = cur.ConciseOutput
	}
	// nor whether animations are stilled (#3813)
	if _, sent := fields["reduceMotion"]; !sent {
		in.ReduceMotion = cur.ReduceMotion
	}
	// nor Increase contrast, which pages before it never sent
	if _, sent := fields["contrast"]; !sent {
		in.Contrast = cur.Contrast
	}
	// nor what this magpie is called, which pages before it never sent
	// (starballl on X): a page that leaves it out keeps it
	// nor whether the loading bird is kept off
	if _, sent := fields["noBird"]; !sent {
		in.NoBird = cur.NoBird
	}
	// nor whether Routing's names open their settings, set by its row in
	// General's Advanced alone
	in.NoNameLinks = cur.NoNameLinks
	// nor whether a plain open of magpie shows its window, set by its row
	// in General's Advanced alone
	in.OpenInTray = cur.OpenInTray
	// nor whether a Quit asks first while agents go through magpie
	// (zhujiu on Discord), which the Quit question sets too
	if _, sent := fields["quitNoAsk"]; !sent {
		in.QuitNoAsk = cur.QuitNoAsk
	}
	if _, sent := fields["replyModel"]; !sent {
		in.ReplyModel = cur.ReplyModel
	}
	// nor whether plugins and skills are checked (gandli on X): a page
	// from before the switch leaves the user's choice as it is
	if _, sent := fields["skillCheckOff"]; !sent {
		in.SkillCheckOff = cur.SkillCheckOff
	}
	if _, sent := fields["directContext"]; !sent {
		in.DirectContext = cur.DirectContext
	}
	// nor what the allowance cards leave off (Yi_timeL on X)
	if _, sent := fields["cardHide"]; !sent {
		in.CardHide = cur.CardHide
	}
	// nor how many of them stand side by side (VIDDsys39 on X)
	if _, sent := fields["cardColumns"]; !sent {
		in.CardColumns = cur.CardColumns
	}
	in.AgentOrder, in.AgentsHidden, in.AgentsShown = cur.AgentOrder, cur.AgentsHidden, cur.AgentsShown
	// and what other pages keep here: which models an agent is shown, and
	// everything the user said of a model anywhere else in the app, set on
	// its own. The per-model maps are carried whole rather than named one
	// by one, so a map added later is not silently dropped here.
	//
	// HiddenModels, PickedModels and OrderedModels are the other way
	// round — keyed by agent, not by "<provider>/<model>" — so they are
	// not among them, and belong to the Agents page.
	in.Visible, in.HiddenModels, in.OrderedModels = cur.Visible, cur.HiddenModels, cur.OrderedModels
	in.PickedModels = cur.PickedModels           // "only models I pick" (#1337)
	in.OwnModelsHidden = cur.OwnModelsHidden     // an agent's own models left out (#1642)
	in.OwnModelsShown = cur.OwnModelsShown       // and Codex's switched on under Usage only
	in.PickerTiersHidden = cur.PickerTiersHidden // Claude /model tier rows left out when lineup replaced
	in.PicksJoin = cur.PicksJoin                 // a provider's picks taken in (eiyuuzaki2333)
	in.FastPicks = cur.FastPicks                 // switched in the agents' pickers (#954)
	in.UltraPicks = cur.UltraPicks               // and sent Ultrafast (#1954)
	in.AgentEfforts = cur.AgentEfforts           // picked in an agent's row (#1003)
	in.PluginOptions = cur.PluginOptions         // set on its own (plugin-option)
	settings.CarryPerModel(&in, &cur)
	in.LAN, in.LANKey = cur.LAN, cur.LANKey
	in.LANKeyID = cur.LANKeyID
	// Keep existing notification settings on disk without accepting edits from older clients.

	in.Port = cur.Port         // set on its own (port), which moves the gateway
	in.AllowIPs = cur.AllowIPs // set on its own (allowips)
	in.Tunnels = cur.Tunnels   // set on its own (tunnels)
	in.LocalKey = cur.LocalKey // set on its own (local-key)
	in.HTTPS = cur.HTTPS
	in.RouterNote = cur.RouterNote               // set on its own (the Library's servers/hub-note)
	in.RouterAllTools = cur.RouterAllTools       // set on its own (the Library's servers/hub-tools)
	in.RouterNoCode = cur.RouterNoCode           // set on its own (the Library's servers/hub-code)
	in.MCPTelemetry = cur.MCPTelemetry           // set on its own (the Library's servers/no-track)
	in.GitHubToken = cur.GitHubToken             // set on its own (github-token), never sent to the page
	in.ProxyCustom = cur.ProxyCustom             // set by settings.Save from the proxy, never by the page
	in.PluginProxyCustom = cur.PluginProxyCustom // and plugin downloads' from theirs
	in.ProxyNames = cur.ProxyNames
	in.Proxies = cur.Proxies                           // set on its own (proxies), the password never sent to the page
	in.ClaudeCodeNoDownload = cur.ClaudeCodeNoDownload // set on its own (claude-code-download)

	in.AgentTelemetryOff = cur.AgentTelemetryOff // set on its own (agent-telemetry), which writes the agents' files
	// the request archive on this computer: the archive's switch while no
	// S3 bucket or Azure Blob container, and its size in settings.json only
	in.RequestArchiveLocal = cur.RequestArchiveLocal
	in.QuotaReads = cur.QuotaReads               // set on its own (quota-reads)
	in.ClaudeReads = cur.ClaudeReads             // and this (quota-reads)
	in.UsageOrder = cur.UsageOrder               // the Usage page's, dragged there
	in.PluginPageOrder = cur.PluginPageOrder     // the sidebar plugin pages, dragged there
	in.PluginPagesFolded = cur.PluginPagesFolded // and folded under their heading (nav/fold)
	in.NavFolded = cur.NavFolded                 // the sidebar's other groups folded (nav/fold)
	in.ProviderGroups = cur.ProviderGroups       // the Providers page's own groups (providers/groups)
	// and where its Ungrouped goes among them, folded or not (the same route)
	in.ProviderUngroupedAt, in.ProviderUngroupedFolded = cur.ProviderUngroupedAt, cur.ProviderUngroupedFolded
	// and the Gateway page's keys' usage lines hidden, set there (gateway-key-usage)
	in.GatewayKeysUsageHidden = cur.GatewayKeysUsageHidden
	// and the allowance cards the Usage page's Overview leaves out, set there
	in.UsageCardsHidden = cur.UsageCardsHidden
	// and the clears of usage made on the Usage page
	in.UsageCleared = cur.UsageCleared
	// and the names and icons given to clients on the Requests page
	in.ClientLooks = cur.ClientLooks
	// and the providers its Overview shows inside another's card, set there
	in.UsageBound = cur.UsageBound
	// how agents' lists name models, set on its own for the agents to be told
	in.PlainNames, in.IDNames = cur.PlainNames, cur.IDNames
	in.AgentSuffix = cur.AgentSuffix   // and each agent's own (agent-suffix)
	in.BareModelIDs = cur.BareModelIDs // set on its own (bare-ids)
	in.BareModelIDsOnly = cur.BareModelIDsOnly
	in.BusyLoad = cur.BusyLoad           // and so is this (busy-load)
	in.FullContext = cur.FullContext     // set on its own (full-context)
	in.DefaultWindow = cur.DefaultWindow // and so is Default window
	in.CompactAt = cur.CompactAt         // and so is the threshold
	in.AgentCompacts = cur.AgentCompacts // and each agent's own (agent-compact)
	// and where in its window each compacts (agent-compact-pct)
	in.AgentCompactPcts = cur.AgentCompactPcts
	in.AgentContexts = cur.AgentContexts // and the windows each is told (agent-contexts)
	in.ContextCap = cur.ContextCap       // and the longest window of every model (context-cap)
	in.ContextCapAll = cur.ContextCapAll // and whether it holds the user's own windows
	// Codex's background compaction, set on its own (codex-async-compact)
	in.CodexAsyncCompact, in.CodexAsyncCompactPercent = cur.CodexAsyncCompact, cur.CodexAsyncCompactPercent
	// Claude Desktop's list, set in its row on the Agents page
	in.DesktopLongest = cur.DesktopLongest
	// and whether it runs in a folder of its own, set there too (#5671)
	in.DesktopIsolated = cur.DesktopIsolated
	// and whether its Code tab has a Claude Code folder of its own (#6459)
	in.DesktopIsolatedClaude = cur.DesktopIsolatedClaude
	in.DesktopIsolatedClaudeChosen = cur.DesktopIsolatedClaudeChosen
	// and the Get started card put away, from the card itself
	in.GuideHidden = cur.GuideHidden

	// Desktop's subagent model is set in its Agents row.
	in.DesktopSubagentModel = cur.DesktopSubagentModel
	in.AgySubagentModel = cur.AgySubagentModel // and Antigravity CLI's, in its row
	in.DesktopGateway = cur.DesktopGateway     // Desktop's address, set in its row
	in.CodexServiceTier = cur.CodexServiceTier // codex-service-tier
	in.CodexClient = cur.CodexClient           // codex-client
	in.CodexDaybreak = cur.CodexDaybreak       // codex-daybreak, the codex provider's editor
	in.OrcaCodexAsTUI = cur.OrcaCodexAsTUI     // set in Orca's row
	// and the model DeepSeek Harness compacts on, set in its row
	in.DshCompactModel = cur.DshCompactModel
	in.DesktopSubagentEffort = cur.DesktopSubagentEffort
	in.ChinaMirror = cur.ChinaMirror // the Plugins page's, set on its own
	in.NPMRegistry = cur.NPMRegistry // and its npm registry
	// which Codex accounts spend a reset by themselves, set on the Usage card
	in.CodexAutoReset = cur.CodexAutoReset
	in.CodexAutoResetOnly = cur.CodexAutoResetOnly // and at which of the two times
	in.CodexResetLead = cur.CodexResetLead         // and how early before one expires (codex-reset-lead)
	// and which resets, by the days they have left (codex-reset-days)
	in.CodexResetDaysLeast, in.CodexResetDaysMost = cur.CodexResetDaysLeast, cur.CodexResetDaysMost
	in.CodexResetWait = cur.CodexResetWait // and how near a week's renewal none is (codex-reset-wait)
	// and which of them spend their credits, set there too
	in.CodexNoCredits = cur.CodexNoCredits
	in.CodexCreditsLast = cur.CodexCreditsLast   // and which only after everything else
	in.CodexCreditsFirst = cur.CodexCreditsFirst // and which before another account
	// and which plugin accounts spend their wallet past the plan, set there too
	in.PluginSpendsWallet = cur.PluginSpendsWallet
	in.ClaudeWarmAtOf = cur.ClaudeWarmAtOf
	// the zones the times of day were typed in: the browser's, sent as
	// clockZone (not a setting), for each this save changes. The CLI
	// sends none, so a time it sets is on this computer's clock.
	var zone string
	_ = json.Unmarshal(fields["clockZone"], &zone)
	in.ClocksSetIn(cur, zone)
	// and the text size, which the keyboard changes too (text-size)
	in.TextSize = cur.TextSize
	// and the quick panel's shortcut, set on its own (panel-shortcut)
	// gateway mode, set on its own (gateway-mode)
	in.GatewayMode = cur.GatewayMode
	in.NoAccountDiscovery = cur.NoAccountDiscovery // set on its own (account-discovery, or the CLI)
	if c := in.Contrast; c != "" && c != settings.ContrastMore && c != settings.ContrastNormal {
		return in, fmt.Errorf("contrast is %q, %q or \"\" (as the system), not %q", settings.ContrastMore, settings.ContrastNormal, c)
	}
	return in, nil
}
