package gateway

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/claudeseal"
	"github.com/yetone/magpie/internal/codexcat"
	"github.com/yetone/magpie/internal/codexsummary"
	"github.com/yetone/magpie/internal/lazyre"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/usage"
)

// CodexPath is where Codex's built-in OpenAI provider reaches magpie, as its
// `openai_base_url`. Codex keeps its own sign-in and sends what it would send
// the ChatGPT backend: a request for one of its own models goes on there as
// it came, one for a magpie model (a catalog id, provider/model) is served
// like any other, and the model list is OpenAI's with magpie's added. Ending
// in /backend-api/codex keeps Codex treating it as that backend.
const CodexPath = "/backend-api/codex"

// codexAPIBase is where a Codex signed in with an API key sends its requests;
// its model list still comes from the ChatGPT backend. A var so tests can
// point it elsewhere.
var codexAPIBase = "https://api.openai.com/v1"

// magpieCompaction marks a compaction item magpie made: its summary, which
// only magpie reads back (codexsummary).
const magpieCompaction = codexsummary.Mark

var nativeSealedAgentPayload = lazyre.New(`^gAAAAA[A-Za-z0-9_-]+={0,2}$`)

// codexCompactPrompt and codexSummaryPrefix are Codex's own (Apache-2.0,
// openai/codex, prompts/templates/compact).
const codexCompactPrompt = `You are performing a CONTEXT CHECKPOINT COMPACTION. Create a handoff summary for another LLM that will resume the task.

Include:
- Current progress and key decisions made
- Important context, constraints, or user preferences
- What remains to be done (clear next steps)
- Any critical data, examples, or references needed to continue

Be concise, structured, and focused on helping the next LLM seamlessly continue the work.`

const codexSummaryPrefix = codexsummary.Prefix

func (s *Server) codexBackend(w http.ResponseWriter, r *http.Request) {
	// Responses over a WebSocket, Codex's own way to its provider: each
	// turn is served as its POST is (responses_ws.go), and Codex sends
	// only a turn's new input after the reply it follows (#4058)
	if wantsSocket(r) {
		if strings.TrimPrefix(r.URL.Path, CodexPath) == "/responses" && s.serveResponsesSocket(w, r) {
			return
		}
		http.Error(w, "MegaPie serves a WebSocket on "+CodexPath+"/responses alone", http.StatusUpgradeRequired)
		return
	}
	// the pool's accounts and their model lists say they are this Codex, or
	// newer: the backend serves a model only to a client that knows it
	provider.SawCodexClient(r.Header)
	rest := strings.TrimPrefix(r.URL.Path, CodexPath)
	// a turn of Codex's own is read to codexBodyLimit, one for a magpie
	// model held to the limit of every other route once it is named
	body, ok := s.readRequestBody(w, r, provider.Responses, s.codexLimitOf())
	if !ok {
		return
	}
	var err error
	switch {
	case r.Method == http.MethodGet && rest == "/models":
		s.codexModels(w, r)
		return
	case r.Method == http.MethodPost && (rest == "/images/generations" || rest == "/images/edits") && s.codexDrawsOnPool(w, r, rest, body):
		return
	case r.Method == http.MethodPost && rest == AlphaSearchPath:
		// web.run on a magpie model is searched where the model is
		// served, never relayed on Codex's own sign-in; one of Codex's
		// own models goes through magpie's accounts when its turns do
		// (codexAccounts), else on as it came
		model := modelOf(body)
		if !strings.Contains(model, "/") {
			id, ok := codexAccounts(r, model)
			if !ok {
				break
			}
			body = withModel(body, id)
		}
		s.alphaSearchBody(w, r, body)
		return
	case r.Method == http.MethodPost && (rest == "/responses" || rest == "/responses/compact"):
		var names modelNames
		body, names, err = requestModel(body)
		if err != nil {
			writeError(w, provider.Responses, 400, err.Error())
			return
		}
		// the route that shows it while it is held before routing names
		// it, as handle's and gemini's do (Jason on Discord: a held Codex
		// turn showed as no model, "magpie · 0 on")
		model := names.route
		noteAsked(r.Context(), model)
		// and kept for what Codex is told of the model that ran it
		// (servedOnlyMoved), whatever magpie puts the turn on below
		r = withCodexAsked(r, model)
		// normalize Codex's "fast" word before the configured tier override,
		// as /v1/responses does (gateway.go)
		body = fastTier(body)
		// the service tier set for Codex, in place of the one it asked
		body = codexTiered(r, body)
		body = keyTiered(r, body)
		// The namespace owns the route even if a model is not in the catalog.
		// Unknown providers/groups must fail locally, never fall through to OpenAI.
		if strings.Contains(model, "/") {
			w.Header().Set("X-Models-Etag", codexcat.WithTag(codexCachedListEtag(r), levelsTag(r.Context(), s.Agents.codexListTag())))
			r = r.WithContext(context.WithValue(r.Context(), codexCatalogReply{}, true))
			most := s.bodyLimitOf()
			native := s.nativeCompactionFor(model)
			// a summary magpie asks for a thread over the limit (one of
			// inline images, #7938) goes with its images as a note and
			// long tool outputs clipped, when that brings it under: Codex
			// is told to compact, and the compaction was refused the same
			if int64(len(body)) > most && rest == "/responses" && !native {
				body = summaryUnder(body, most)
			}
			if int64(len(body)) > most {
				writeError(w, provider.Responses, http.StatusRequestEntityTooLarge, overLimit(most).Error()+
					"; this limit is for a MegaPie model, and one of Codex's own models takes up to "+sizeWord(s.codexLimitOf()))
				return
			}
			if rest == "/responses/compact" {
				writeError(w, provider.Responses, 400, "/responses/compact is not supported for megapie models; use a compaction_trigger on /responses")
				return
			}
			// a sealed subagent task goes to a ChatGPT account the model
			// or group has, or is turned away (serve, sealedReader)
			// a provider set to compact natively is asked Codex's own
			// compaction, and its sealed item goes back as it came (#1099)
			body, compact := codexInputAs(body, true, native)
			if compact {
				// on the model set for it, as serve puts each summary
				// ask of a compaction (codexCompactServed)
				s.codexCompact(w, r, body)
				return
			}
			s.serveAgent(w, r, provider.Responses, body, names.client)
			return
		}
		// the ChatGPT backend checks every item id as OpenAI does
		body = plainItemIDs(boundCallIDs(callItemIDs(body)))
		if rest == "/responses/compact" {
			// Codex compacts a thread before its first turn back on one of
			// its own models; the thread's reasoning from another vendor
			// goes, as it does from a turn: with its text in it, the
			// backend refuses the whole compaction over "input[n].content:
			// array too long", and Codex shows it as the turn's error
			// (jue on Discord). A summary magpie made goes as its text.
			body, _ = codexInput(body, false)
			// a compaction another provider sealed: the sign-in can't
			// read it, and nothing here can compact it but its writer
			if cp, foreign := foreignToSignin(body); foreign {
				writeError(w, provider.Responses, 400, checkpointError(refusalNames(access.Caller(r.Context())), model, cp))
				return
			}
			// a key held to some accounts (#905) may not spend the sign-in
			// compaction still relays on: refused as its turns are (#967),
			// with nothing asked of OpenAI — and refused when the sign-in
			// can't be shown to be the key's, switched off or gone
			on := compactOn(r, model)
			// a seal only its writer reads (#1099, #2271): a compact
			// carrying one magpie recorded the writer of is judged here —
			// the writer on in magpie answers it signed as the writer, a
			// gone writer is refused with the reason — not relayed to be
			// refused there (#2727)
			writer, gone, _ := sealedCompact(r, model, body)
			if writer != nil {
				on = writer
			}
			// the key's accounts are asked of the account the compact
			// goes to: the writer when it answers it, not the sign-in
			if who, held := compactSigninHeld(r, model, on); held {
				msg := compactHeldError(who, model)
				if writer != nil {
					msg = sealedCompactHeldError(who, model, writer)
				}
				writeError(w, provider.Responses, 403, msg)
				return
			}
			if gone != "" {
				writeError(w, provider.Responses, 400, gone)
				return
			}
			if on != nil {
				// signed as another account, the compact is held at that
				// account's usage cap as its turns are in serve: relayed
				// past serve, a conversation's compactions went on
				// spending a capped account to 100% (yalifesign on X)
				if msg, back, held := s.compactCapped(r.Context(), on, model, body, writer != nil); held {
					if d := time.Until(back); d > 0 {
						w.Header().Set("Retry-After", strconv.Itoa(int(d.Seconds())+1))
					}
					writeError(w, provider.Responses, 429, msg)
					return
				}
				s.codexUpstreamOn(w, r, rest, body, on)
				return
			}
			break // preserve native compaction's existing passthrough
		}
		id, ok := codexAccounts(r, model)
		if !ok {
			id, ok = codexSealedFor(r, model, body)
		}
		if ok {
			// the codex/ in it is magpie's, not Codex's: Codex asked its
			// own model bare (providerPicked)
			r = providerPicked(r)
			// through magpie's accounts, Codex's compaction is the codex
			// provider's to decide as a magpie model's is: sealed natively
			// only with its native compaction on, as only the account that
			// sealed it can read it; off, magpie's summary, which any of
			// them reads (#2582, #2642: one of Codex's own models compacted
			// natively whatever the setting, and the conversation was held
			// to that account)
			body, compact := codexInputAs(withModel(body, id), true, s.nativeCompactionFor(id))
			if compact {
				s.codexCompact(w, r, body)
				return
			}
			s.serveAgent(w, r, provider.Responses, body, names.client)
			return
		}
		// a turn on Codex's own sign-in that masking would change goes
		// to the model the user set for that, as written, as one through
		// magpie's accounts does in serve (maskRouteFor)
		body, _ = codexInput(body, false)
		// a compaction another provider sealed (Copilot's, native) is
		// never relayed to the sign-in, which can't read it: a call
		// beside the conversation goes without it, a turn is refused
		// with why, as one routed is (#1099; echo_ts: every auto-review
		// on codex-auto-review answered 400 invalid_encrypted_content)
		if cp, foreign := foreignToSignin(body); foreign {
			kind := requestCallKind(r.Header, requestSessionMetadata(r.Header, body))
			if !compactionAside(kind, model) {
				writeError(w, provider.Responses, 400, checkpointError(refusalNames(access.Caller(r.Context())), model, cp))
				return
			}
			if b, ok := withoutCompaction(body); ok {
				body = b
			}
		}
		if r.Header.Get(AccountHeader) != "" {
			// relayed as it came, it would go to Codex's own sign-in only
			writeError(w, provider.Responses, 400, AccountHeader+" names one of MegaPie's Codex accounts, and Codex isn't signed in to ChatGPT here with any on in MegaPie")
			return
		}
	}
	if r.Method == http.MethodPost && rest == "/responses" {
		withGatewaySession(w, r)
		var hooked func()
		// Codex's own sign-in: the request hooks, not the middleware
		w, body, hooked = gatewayHooks(w, r, provider.Responses, body)
		defer hooked()
	}
	s.codexUpstream(w, r, rest, body)
}

// summaryUnder is a summary request (one with a compaction_trigger) over
// limit with its inline images as a note and its long tool outputs
// clipped as itemText clips them, when that brings it to limit; any other
// body, or one still over, as it came.
func summaryUnder(body []byte, limit int64) []byte {
	input := getIn(body, "input")
	if !input.IsArray() || !anyInputItem(body, func(item []byte) bool {
		return getIn(item, "type").String() == "compaction_trigger"
	}) {
		return body
	}
	const imageNote = `{"type":"input_text","text":"[Historical image omitted for compaction]"}`
	type span struct {
		start, end  int
		replacement string
	}
	var edits []span
	size := int64(len(body))
	add := func(value gjson.Result, replacement string) {
		end := value.Index + len(value.Raw)
		if len(replacement) >= len(value.Raw) || !at(body, value) {
			return
		}
		edits = append(edits, span{value.Index, end, replacement})
		size -= int64(len(value.Raw) - len(replacement))
	}
	validItems := true
	input.ForEach(func(_, item gjson.Result) bool {
		if !item.IsObject() {
			validItems = false
			return false
		}
		field := "content"
		switch item.Get("type").String() {
		case "function_call_output", "custom_tool_call_output":
			field = "output"
		case "", "message":
		default:
			return true
		}
		v := item.Get(field)
		if field == "output" && v.Type == gjson.String && len(v.Raw) > plainCompactMax {
			text := v.String()
			if len(text) > 4000 {
				b, _ := json.Marshal(clipMiddle(text))
				add(v, string(b))
			}
		}
		if v.IsArray() {
			v.ForEach(func(_, part gjson.Result) bool {
				if part.Get("type").String() == "input_image" && strings.HasPrefix(part.Get("image_url").Raw, `"data:image/`) {
					add(part, imageNote)
				}
				return true
			})
		}
		return true
	})
	if !validItems || size > limit || len(edits) == 0 {
		return body
	}
	out := make([]byte, 0, size)
	last := 0
	for _, e := range edits {
		out = append(out, body[last:e.start]...)
		out = append(out, e.replacement...)
		last = e.end
	}
	return append(out, body[last:]...)
}

// clipMiddle is a long tool output's first and last 2000 bytes, never
// cutting a character in half.
func clipMiddle(text string) string {
	const edge = 2000
	headEnd := edge
	for headEnd > 0 && !utf8.RuneStart(text[headEnd]) {
		headEnd--
	}
	tailStart := len(text) - edge
	for tailStart < len(text) && !utf8.RuneStart(text[tailStart]) {
		tailStart++
	}
	return text[:headEnd] + "\n…\n" + text[tailStart:]
}

// sealedTaskError is what a subagent is told whose task its lead sealed
// when nothing model names can read it. lead is the provider that
// answered the lead, "" when magpie didn't (the lead was one of Codex's
// own models) or has no record of it in the last sealerKeep. A task
// already sealed opens only where it was sealed, so the way on with it
// is said too (#1367). earlier is a provider that answered the lead's
// earlier turns but can't have sealed the task (canSeal): the lead moved
// on to Codex's own model, whose turns magpie keeps no record of, and the
// task was sealed there (plugins#70). Each says what is sealed: the task
// itself, which fork_turns="none" doesn't change (#1855).
func sealedTaskError(model, lead, earlier string) string {
	if earlier != "" {
		return fmt.Sprintf("This subagent's task was sealed by the ChatGPT backend, which answered the agent that sent it on one of Codex's own models (a subagent of this thread put there, or the lead after a switch), and only a ChatGPT account can open it. %s can't. %s answered the lead's earlier turns, but it neither seals a task nor opens one. "+sealedTaskItself+" To go on with this task, have it spawned again from an agent that isn't on Codex's own models.", model, earlier)
	}
	if lead != "" {
		return fmt.Sprintf("This subagent's task was sealed by the server that answered its lead (%s), and only that server can open it; %s can't. "+sealedTaskItself+" Give the subagent the lead's model, or a lead model that isn't served by the ChatGPT backend, so its subagents get a task they can read. To go on with this task, use a model on %s for the lead and the subagent, or have the lead spawn the subagent again.", lead, model, lead)
	}
	return fmt.Sprintf("This subagent's task was sealed by the ChatGPT backend that answered its lead, and only that backend can open it: a ChatGPT account, or the Responses API provider that answered the lead. %s is neither: MegaPie has no record of it answering the lead in the last 30 days. "+sealedTaskItself+" Give the subagent the lead's model, or a lead model that isn't served by the ChatGPT backend, so its subagents get a task they can read. To go on with this task, use the lead's model, or have the lead spawn the subagent again.", model)
}

// sealedTaskItself says what a sealed task is (#1855): spawn_agent's
// message, which the backend that answered the lead returns sealed (its
// function call's encrypted_function_args), and which Codex hands the
// subagent as it came, as its NEW_TASK (codex-rs multi_agents_v2.rs
// agent_message_from_tool). fork_turns="none" leaves only the lead's
// history out of the subagent's first request; the task is still sealed.
const sealedTaskItself = `What is sealed is the task itself: the message the agent that spawned this subagent wrote in spawn_agent, which Codex hands on as the backend sealed it. fork_turns="none" keeps the lead's earlier turns out of the subagent, but not the seal on its task, so it doesn't help here.`

// canSeal says whether the provider id names could have sealed a
// subagent's task, as sealedReader has who can open one: a ChatGPT
// account, or a provider of no sign-in serving the Responses API (a relay
// of the ChatGPT backend, #1109). One magpie can't find is taken as one
// that could.
func canSeal(id string) bool {
	p, err := provider.Find(id)
	if err != nil || p == nil {
		return true
	}
	if p.Account != nil && !p.IsPlugin() {
		return p.Account.Agent == "codex"
	}
	return provider.CodexMaySeal(*p)
}

// sealedReader is who can read a subagent's task its lead sealed: a
// ChatGPT account (#619). The ChatGPT backend seals spawn_agent's message
// for a lead it answers as it came (passthrough, a Codex account a group
// has as well), and only it opens it again. A provider that relays the
// ChatGPT backend's Responses API (Sub2API, #1109) seals its lead's tasks
// as well and opens them again: it reads the task when it answered the
// lead (lead, the provider id), and the task is relayed to it as it came,
// on Responses, never translated. sealers are the providers that answered
// the agents the sealed messages came from: the lead, for a subagent's
// task, and the conversation itself, for a lead its subagent's sealed reply
// comes back to (#1237) — the subagent, sent a task sealed there, had to be
// on that provider too.
func (s *Server) sealedReader(p provider.Provider, model string, sealers []string) bool {
	if p.Account != nil && p.Account.Agent == "codex" {
		return true
	}
	return provider.CodexMaySeal(p) && slices.Contains(sealers, p.ID) && slices.Contains(modelProtocols(p, model), provider.Responses)
}

// sealedReaders keeps of cands those that can read a sealed subagent task,
// pl's order, held, capped and unlisted with them.
func (s *Server) sealedReaders(cands []candidate, pl planned, sealers []string) ([]candidate, planned) {
	var kept []candidate
	var order []Weighed
	for i, c := range cands {
		if s.sealedReader(c.p, c.model, sealers) {
			kept = append(kept, c)
			order = append(order, pl.order[i])
		}
	}
	cands, pl.order = kept, order
	pl.held = lessThose(pl.held, func(c *candidate) bool { return !s.sealedReader(c.p, c.model, sealers) })
	pl.capped = lessThose(pl.capped, func(c *candidate) bool { return !s.sealedReader(c.p, c.model, sealers) })
	// the accounts whose list lacks the model, which a native compaction's
	// writer is taken back from (checkpointReaders), are narrowed alike
	var unlisted []candidate
	var unlistedW []Weighed
	for i, c := range pl.unlisted {
		if s.sealedReader(c.p, c.model, sealers) {
			unlisted = append(unlisted, c)
			unlistedW = append(unlistedW, pl.unlistedW[i])
		}
	}
	pl.unlisted, pl.unlistedW = unlisted, unlistedW
	return cands, pl
}

// leadProvider is the provider that answered a subagent's lead, the
// thread parent names, in any scope magpie routed it in: "" when it
// answered none of the lead's turns, or so long ago it no longer counts.
// Given a lead's own conversation, it is the provider that answered the
// lead.
func leadProvider(scope, parent string) string {
	parent = strings.TrimSpace(parent)
	if parent == "" {
		return ""
	}
	sticks.Lock()
	defer sticks.Unlock()
	st, had := stickOf(scope + "|" + parent) // reads what's kept on disk too
	if !had {
		for k, v := range sticks.m {
			if strings.HasSuffix(k, "|"+parent) && (!had || v.at.After(st.at)) {
				st, had = v, true
			}
		}
	}
	if !had || time.Since(st.at) > stickKeep {
		return ""
	}
	id, _, _ := strings.Cut(st.who, "@") // an account: provider@user
	id, _, _ = strings.Cut(id, "#")      // a key: provider#key
	return id
}

// sealerKeep is how far back the usage log is read for who answered a
// lead whose answerer affinity no longer remembers (#1367).
const sealerKeep = 30 * 24 * time.Hour

// loggedAnswer is who the usage log has answering a conversation: the
// provider, and the key or account as candidate.who names it ("" when the
// record doesn't tell).
type loggedAnswer struct {
	provider, who string
	at            time.Time
}

// loggedAnswers are the answers the usage log has to these conversations
// (a lead's thread, a request's own) in the last sealerKeep, the latest
// first: who could have sealed a message in them when affinity has let it
// go — a day and more since, a restart past the conversations
// affinity.json keeps, or the lead's last reply breaking off
// (unanswered), after which nothing could answer the lead again to be
// remembered (#1367). A call refused or failed answered nothing, a title
// isn't the conversation's own turn, and Codex's own sign-in (the ChatGPT
// backend, relayed as it came) is no provider here: a lead it answered is
// told of as one sealed by the ChatGPT backend. That relay is a row whose
// provider is openai (one written before it named the account, or a call
// sent with an API key) or codex with the API host alone. A row an account
// answered names that account in Host ("host as email", provider.Where)
// and still counts.
func loggedAnswers(convs ...string) []loggedAnswer {
	convs = slices.DeleteFunc(slices.Clone(convs), func(c string) bool { return strings.TrimSpace(c) == "" })
	if len(convs) == 0 {
		return nil
	}
	var all []loggedAnswer
	// a provider renamed since answered by the id it has now, the one
	// its candidates have (cybercaius: a renamed provider was told apart
	// from itself)
	renamed := provider.UsageRenames()
	usage.VisitSessions(time.Now().Add(-sealerKeep), convs, func(r usage.Record) {
		// the provider that answered, not one a deleted provider's
		// calls were merged into on the Usage page (Renames.Own)
		r.Provider = renamed.Own(r.Provider, r.Time)
		if r.Provider == "" || r.Provider == "magpie" || r.IsRejected() || r.IsReported() || r.Status <= 0 || r.Status >= 400 || r.Computer != "" || isTitleKind(r.Kind) {
			return
		}
		// ponytail: host " as " is provider.Where. A relay that starts
		// writing Host that way would be counted as a lead's answerer.
		ownRelay := r.Provider == "openai" || (r.Provider == "codex" && !strings.Contains(r.Host, " as "))
		if ownRelay && strings.HasPrefix(r.Endpoint, CodexPath) {
			return // Codex's own sign-in
		}
		a := loggedAnswer{provider: r.Provider, at: r.Time}
		switch {
		case r.ProviderAccount != "":
			a.who = r.Provider + "@" + strings.ToLower(r.ProviderAccount)
		case r.ProviderKeyID != "":
			a.who = r.Provider + "#" + r.ProviderKeyID
		}
		all = append(all, a)
	})
	slices.SortStableFunc(all, func(a, b loggedAnswer) int { return b.at.Compare(a.at) })
	return all
}

// loggedAnswerers are the providers of loggedAnswers, each once, the
// latest first.
func loggedAnswerers(convs ...string) []string {
	var ids []string
	for _, a := range loggedAnswers(convs...) {
		if !slices.Contains(ids, a.provider) {
			ids = append(ids, a.provider)
		}
	}
	return ids
}

// leadFirst puts first the account that answered the lead, the thread
// parent names, in scope: the one that sealed its subagent's task, which
// another account may not open, as it doesn't another's reasoning.
func leadFirst(scope, parent string, cands []candidate, pl planned) ([]candidate, planned, string) {
	parent = strings.TrimSpace(parent)
	if parent == "" {
		return cands, pl, ""
	}
	sticks.Lock()
	st, had := stickOf(scope + "|" + parent)
	if !had {
		// a group with rules keeps the lead's conversation under its
		// first words too
		for k, v := range sticks.m {
			if strings.HasPrefix(k, scope+"|") && strings.HasSuffix(k, "|"+parent) {
				st, had = v, true
				break
			}
		}
	}
	sticks.Unlock()
	if !had || time.Since(st.at) > stickKeep {
		// affinity let the lead go: the usage log still has which key or
		// account answered it (#1367)
		st = stick{}
		for _, a := range loggedAnswers(parent) {
			if a.who != "" {
				st.who = a.who
				break
			}
		}
		if st.who == "" {
			return cands, pl, ""
		}
	}
	for i := 1; i < len(cands); i++ {
		if c := &cands[i]; c.sameVendor(st.who, st.model) {
			cands, pl.order = firstTo(cands, i), firstTo(pl.order, i)
			return cands, pl, c.rest
		}
	}
	if len(cands) > 0 && cands[0].sameVendor(st.who, st.model) {
		return cands, pl, cands[0].rest
	}
	return cands, pl, ""
}

// Only native sealed agent tasks need this guidance. Other encrypted_content
// fields (including ordinary model history) keep their existing handling.
//
// It is asked of every Responses request, up to three times, and almost
// none has an agent message. The input is walked in place (inputItems), not
// listed, and an item is decoded only when its bytes could spell
// agent_message: the type's letters and underscore are written as they
// are or escaped as \uXXXX, so an item with neither can't have that type.
// Decoding every item cost a long Codex request about 560 KB each time.
func hasSealedAgentMessage(body []byte) bool {
	sealed, _ := sealedAgentMessage(body)
	return sealed
}

// MultiAgentV2 labels a send_message with MESSAGE and a task with NEW_TASK
// (codex-rs protocol.rs to_model_input_item).
func sealedAgentMessage(body []byte) (sealed, message bool) {
	// every item is a slice of the body: with no agent_message in it, as
	// written or through an escape, no item can be one, and its input
	// isn't walked (~0.9 ms a 2 MB Codex turn, asked up to three times)
	if !mayBeAgentMessage(body) {
		return false, false
	}
	sealedWalk(body, func(raw []byte) bool {
		if !mayBeAgentMessage(raw) || !sealedAgentItem(raw) {
			return true
		}
		sealed = true
		for _, part := range gjson.GetBytes(raw, "content").Array() {
			if part.Get("type").Str == "input_text" && strings.HasPrefix(part.Get("text").Str, "Message Type: MESSAGE\n") {
				message = true
				break
			}
		}
		return false
	})
	return sealed, message
}

// sealedWalk walks a body's input items for hasSealedAgentMessage; a test
// counts its walks.
var sealedWalk = inputItems

// mayBeAgentMessage says raw, an input item, holds agent_message as it is
// or a \u escape that could write one of its characters (mayEscapeASCII).
func mayBeAgentMessage(raw []byte) bool {
	return bodyHasBytes(raw, agentMessageBytes) || mayEscapeASCII(raw)
}

var agentMessageBytes = []byte("agent_message")

// sealedAgentItem says raw, an input item, is an agent message with a
// native sealed payload.
func sealedAgentItem(raw []byte) bool {
	var item struct {
		Type    string          `json:"type"`
		Content json.RawMessage `json:"content"`
	}
	if decodeJSONView(raw, &item) != nil || item.Type != "agent_message" {
		return false
	}
	for _, content := range elementsOf(trimJSON(item.Content)) {
		var part struct {
			Type             string `json:"type"`
			EncryptedContent string `json:"encrypted_content"`
		}
		if decodeJSON(content, &part) == nil && part.Type == "encrypted_content" && nativeSealedAgentPayload.MatchString(part.EncryptedContent) {
			return true
		}
	}
	return false
}

// compactSigninHeld is the calling key when its accounts (#905) hold a
// native compaction off the account Codex is signed in to. Compaction
// relays as it came (#876, the encrypted history in it readable only by
// the ChatGPT backend that sealed it), so it spends that sign-in with
// nothing of the key asked — and the gate fails closed: a held key may
// compact only where the sign-in can be shown to be one of the key's
// accounts (AllowsAccount), so a Codex switched off in magpie, or
// signed in to ChatGPT nowhere magpie can resolve, is refused as an
// account the key may not use is, the relay reaching the sign-in all
// the same. Codex signed in with its own API key (auth.json's
// auth_mode) spends no account the key's list governs, and is the one
// allowance. A key held to some models alone (#882) still compacts as
// it always did, its holds asked on /responses where its turns go.
//
// One held by its agent alone (HeldToAgent) is only where that names
// Codex's accounts: a relay kept to other agents says nothing of the
// sign-in.
func compactSigninHeld(r *http.Request, model string, on *provider.Provider) (access.Identity, bool) {
	who := access.Caller(r.Context())
	if !accountHoldsOn(r, "codex") || provider.CodexAPIKeySignedIn() {
		return who, false
	}
	if on != nil {
		// compacted on another of Codex's accounts (compactOn): the key
		// holds that one, not the sign-in
		return who, !who.AllowsAccount(on.ID, on.AccountID())
	}
	p, _, ok := provider.Resolve("codex/" + model)
	if !ok || p.Account == nil || p.Account.Agent != "codex" || !who.AllowsAccount(p.ID, p.AccountID()) {
		return who, true
	}
	return who, false
}

// compactHeldError is what a native compaction is refused with on a key
// whose accounts (#905) don't take in the sign-in Codex compacts on:
// native compaction has no other route — the encrypted history in the
// request is bound to that account — so the message says the two ways
// out, not the accounts alone.
//
// Held by the agent asking alone, no key is named: it is told what its
// turns are (agentAccountsError).
func compactHeldError(who access.Identity, model string) string {
	if who.AgentOnly() {
		return fmt.Sprintf("Native compaction for %s goes through the account Codex is signed in to, and has no other route. %s", model, agentAccountsError(who, "codex/"+model))
	}
	return fmt.Sprintf("Native compaction for %s goes through the account Codex is signed in to, which the gateway key %q may not use; it may use %s. Native compaction has no other route: add the signed-in account to the key in MegaPie's Gateway page, or use one of MegaPie's models, whose compaction goes through a compaction_trigger on /responses and the key's accounts.",
		model, who.KeyName, keyAccountNames(who))
}

// sealedCompactHeldError is compactHeldError for a compact sealed by
// writer, another of Codex's accounts, which only it can read (#2727).
func sealedCompactHeldError(who access.Identity, model string, writer *provider.Provider) string {
	shown := "the original account"
	if refusalNames(who).names(writer.ID, writer.AccountID()) {
		shown = writer.AccountShown(writer.Account.User)
	}
	if who.AgentOnly() {
		return fmt.Sprintf("This conversation's native compaction for %s was sealed by %s, and only that account can read it. %s Or start a new conversation.", model, shown, agentAccountsError(who, "codex/"+model))
	}
	return fmt.Sprintf("This conversation's native compaction for %s was sealed by %s, and only that account can read it; the gateway key %q may not use it; it may use %s. Add %s to the key in MegaPie's Gateway page, or start a new conversation.",
		model, shown, who.KeyName, keyAccountNames(who), shown)
}

// compactOn is the account a native compaction of one of Codex's own
// models goes to in place of the ChatGPT sign-in it would relay on: one of
// Codex's other accounts on in magpie while the sign-in is paused there
// (#263, the user's own account kept for Codex's remote control, Computer
// Use and the like, another doing the work). Its turns already go to the
// others (codexAccounts, routing passing the paused one over); relayed as
// it came, compaction alone still spent the paused account — and on
// history the others sealed. The first not resting is taken, else the
// first. nil keeps the relay to the sign-in: not paused, or nothing else
// on, or Codex on an API key.
func compactOn(r *http.Request, model string) *provider.Provider {
	if model == "" || strings.Contains(model, "/") || apiKey(r.Header) || r.Header.Get(AccountHeader) != "" {
		return nil
	}
	p, _, ok := provider.Resolve("codex/" + model)
	if !ok || p.Account == nil || p.Account.Agent != "codex" || !p.OwnPaused() {
		return nil
	}
	others := p.AlsoOn()
	// one whose sign-in its vendor revoked is the last asked (#1793), as
	// is one signed out otherwise, its refresh refused (signed_out.go)
	revoked := provider.SignedOut()
	// one held at its usage cap after those that aren't: the compact is
	// refused at its cap (compactCapped), not spent past it
	now := time.Now()
	for i, o := range others {
		if !(&candidate{p: o, model: model, rest: o.ID}).rests() && !revoked.Out(&o) && capHeld(&o, &o, model, now) == nil {
			return &others[i]
		}
	}
	for i, o := range others {
		if !(&candidate{p: o, model: model, rest: o.ID}).rests() && !revoked.Out(&o) {
			return &others[i]
		}
	}
	for i, o := range others {
		if !revoked.Out(&o) {
			return &others[i]
		}
	}
	if len(others) > 0 {
		return &others[0]
	}
	return nil
}

// compactCapped says why a native compaction relayed signed as on
// (compactOn, or the account that sealed it) is held at on's usage cap,
// as serve holds a turn there (nearCapHeld): at the cap, or short of it
// by what a turn there is taken to spend. sealed: only on can read the
// compaction, so the words say no other account is asked. Near its cap,
// it reads again first when turns came back that no reading is known to
// have, as a turn does (nearCapAgain): held on them without, a compact
// was refused at 84% of a 98% cap on turns the every-minute reading had
// already counted (baranwang on X).
func (s *Server) compactCapped(ctx context.Context, on *provider.Provider, model string, body []byte, sealed bool) (string, time.Time, bool) {
	c := candidate{p: *on, model: model, rest: on.ID}
	turn := capTurn{candidate: &c}
	used, ahead, near := s.nearCapOf(&turn, time.Now())
	if near {
		s.refreshNearCap(ctx, &c, used, ahead, false)
	}
	now := time.Now()
	h := s.nearCapHeld(&turn, now)
	if h == nil {
		return "", time.Time{}, false
	}
	c.capped = h
	ws := barredOf([]candidate{c}, &c.p, false, provider.Responses)
	if cp, ok := checkpointOf(body); ok && sealed {
		msg, back := checkpointCappedError(ctx, model, cp, ws, now)
		return msg, back, true
	}
	msg, back := cappedError(model, toldTo(access.Caller(ctx), ws), now)
	return msg, back, true
}

// codexAccounts is what a request for one of Codex's own models is served
// as when Codex is signed in to ChatGPT and more of its accounts are on in
// magpie: the codex subscription's model (codex/<model>), which goes to the
// account Codex is signed in to and, when that one is out of its allowance
// or rate limited, on to the next — as it can't when relayed as it came.
// A gateway key held to some models or accounts (#882, #905) is served
// through it always, alone no less: the relay would spend Codex's own
// sign-in with nothing of the key asked, its accounts and its models both.
// codexHeldKnown is provider.CodexUsedUpKnown, which tests set.
var codexHeldKnown = provider.CodexUsedUpKnown

func codexAccounts(r *http.Request, model string) (string, bool) {
	h := r.Header
	if model == "" || strings.Contains(model, "/") || apiKey(h) {
		return "", false
	}
	id := "codex/" + model
	p, _, ok := provider.Resolve(id)
	// one account named is found among them however many are on
	pinned := h.Get(AccountHeader) != ""
	// an account held to a limit, or set not to spend its credits, goes
	// through routing, which holds it there, even alone: relayed as it
	// came, nothing would
	if ok && p.Account != nil && p.Account.Agent == "codex" && p.AccountLimited() {
		return id, true
	}
	// the key's holds are served, not relayed past: a key held to some
	// models or accounts goes through routing, which holds it to them,
	// where the relay as it came asks nothing of the key — an account it
	// may not use spent, a model it may not asked for. Neither list set,
	// the relay is the key's as it always was
	_, keyHeld := keyHolds(r)
	if keyHeld || accountHoldsOn(r, "codex") {
		return id, true
	}
	// Codex's sign-in known to be out (of its allowance, no credits): a
	// Codex started before magpie took its turns over (codex.out) still
	// sends them to its built-in provider, and relayed as they came each
	// one met the same refusal until Codex was restarted, which then sent
	// them to magpie as codex/<model> (unsplashz on Discord). Served as
	// that restarted Codex's are, they go where routing sends them, with
	// no restart. A request signed by an account magpie doesn't have goes as it came
	if ok && p.Account != nil && p.Account.Agent == "codex" && codexHeldKnown() {
		if acct := h.Get("chatgpt-account-id"); acct == "" || acct == provider.CodexSignedInAccount() {
			return id, true
		}
	}
	if !ok || p.Account == nil || p.Account.Agent != "codex" || len(p.AlsoOn()) == 0 && !pinned {
		return "", false
	}
	return id, true
}

// codexSealedFor is codexAccounts for a request magpie would relay as it
// came to Codex's own sign-in, the one account on, that carries a native
// compaction magpie recorded the writer of: it goes through routing,
// which sends it only to that writer or answers why not
// (checkpointReaders, checkpointError). Relayed, it reached the sign-in
// whoever sealed it, and was refused there (#2642: the account that
// compacted it switched off, the one left was sent it).
func codexSealedFor(r *http.Request, model string, body []byte) (string, bool) {
	if model == "" || strings.Contains(model, "/") || apiKey(r.Header) {
		return "", false
	}
	if _, sealed := checkpointOf(body); !sealed {
		return "", false
	}
	id := "codex/" + model
	if p, _, ok := provider.Resolve(id); !ok || p.Account == nil || p.Account.Agent != "codex" {
		return "", false
	}
	return id, true
}

// sealedCompact judges a legacy compact whose input carries a seal magpie
// recorded the writer of (#2727): the writer on in magpie answers it,
// signed as the writer — a seal only its writer reads (#1099, #2271), and
// relayed as it came the compact reaches the sign-in, which another
// account's seal refuses, its reason unread. A writer gone (signed out,
// lapsed, paused, switched off, kept from the model) is refused here with
// the same words the same request on /responses gets (checkpointError,
// #2642). The sign-in's pause (compactOn) changes the signature, not the
// judgment. judged is false for what goes as it came: a seal a magpie
// key's candidate wrote, a request signing with its own
// chatgpt-account-id (a Codex under another CODEX_HOME — codexServed's
// caution), a provider or sign-in state magpie cannot read, and the
// sign-in's own seal while the sign-in can still be asked (the backend
// takes its own).
func sealedCompact(r *http.Request, model string, body []byte) (writer *provider.Provider, gone string, judged bool) {
	cp, ok := checkpointOf(body)
	if !ok || strings.Contains(cp.Who, "#") {
		return nil, "", false
	}
	if acct := r.Header.Get("chatgpt-account-id"); acct != "" && acct != provider.CodexSignedInAccount() {
		return nil, "", false
	}
	p, err := provider.Find(cp.Provider)
	if err != nil || p.Account == nil || p.Account.User == "" {
		return nil, "", false
	}
	if len(provider.Logins(func() string {
		if p.Account.Agent != "" {
			return p.Account.Agent
		}
		return cp.Provider
	}())) == 0 {
		return nil, "", false
	}
	// whether the writer can be asked is checkpointGone's walk: for a
	// writer gone it answers with the reason, for one on and serving the
	// seal's model its answer is checkpointNotRouted — its own words for a
	// healthy writer (native_compaction.go)
	why, _ := checkpointGone(model, "account", cp, false)
	healthy, _ := checkpointNotRouted(model, "")
	if why != healthy {
		return nil, checkpointError(refusalNames(access.Caller(r.Context())), model, cp), true
	}
	user := strings.TrimPrefix(cp.Who, cp.Provider+"@")
	// the writer is matched by its email, as the record holds the account
	// user: two Team seats of one email read as one here, and a compact
	// sealed by either relays as it came — the old forwarding, not worse
	// (only the sign-in's own tokens go out unchanged)
	if strings.EqualFold(p.Account.User, user) {
		return nil, "", true // the sign-in's own: relayed as it came
	}
	others := p.AlsoOn()
	for i := range others {
		if o := others[i]; o.Account != nil && strings.EqualFold(o.Account.User, user) {
			return &others[i], "", true
		}
	}
	// on and serving, yet not among the accounts on: goes as it came
	return nil, "", false
}

// withModel is a request body asking for another model; a body of null
// goes as it came (it was a panic, writing into no map).
func withModel(body []byte, model string) []byte {
	q, err := rawObject(body)
	if err != nil || q == nil {
		return body
	}
	q["model"], _ = json.Marshal(model)
	b, err := marshalJSON(q)
	if err != nil {
		return body
	}
	return b
}

func (s *Server) codexUpstream(w http.ResponseWriter, r *http.Request, rest string, body []byte) {
	s.codexUpstreamOn(w, r, rest, body, nil)
}

// codexUpstreamOn is codexUpstream signed by the account on instead of
// Codex's own sign-in, when on isn't nil (compactOn).
func (s *Server) codexUpstreamOn(w http.ResponseWriter, r *http.Request, rest string, body []byte, on *provider.Provider) {
	// a gateway key's turn on Codex's own sign-in waits for its key's slot
	// here, outside serve (key_slots.go); its agent gone, nothing is sent
	if _, err := keySlot(r.Context()); err != nil {
		return
	}
	start := time.Now()
	usage.Saw(agentOf(r))
	// Codex's own turns come here from the mux, not through serve: the
	// row written below sums this call's tries in its own context (#4456)
	r = r.WithContext(countBytes(r.Context()))
	// Claude's blocks magpie gave Codex (claudeseal) are Claude's alone:
	// to OpenAI each item is its summary, as before magpie carried them
	body = withoutClaudeSeals(body)
	base := provider.CodexBase
	if apiKey(r.Header) && rest != "/models" {
		base = codexAPIBase
	}
	if r.Method == http.MethodPost && rest == "/responses" && base == provider.CodexBase {
		// a replayed web search the request doesn't declare the tool for
		// is refused by the ChatGPT backend (#1270), as on an account's
		body = provider.DeclareSearch(body, strings.EqualFold(r.Header.Get("X-OpenAI-Internal-Codex-Responses-Lite"), "true"))
	}
	if r.Method == http.MethodPost && base == provider.CodexBase {
		// a call in the history by a name the backend refuses (another
		// provider's model wrote it) turned every turn and compaction
		// away, as on an account's (provider.CodexToolNames, wing3556)
		body = provider.CodexToolNames(body)
		// and a citation without the offsets the backend's schema wants,
		// another vendor's Responses reply's (Volcengine Ark's
		// url_citation) as Codex stored it, turned them away alike
		// (#4921)
		body = withoutOffsetlessCitations(body)
		// a client-written service_tier the ChatGPT backend refuses (such
		// as "flex", an OpenAI API billing tier) would 400 every turn of
		// the thread (#7793); keep only the tiers the backend takes,
		// matching provider.codexBody on /v1/responses
		body = codexTierTakenOut(body)
	}
	// at a level the calling key may use (key_levels.go); the row says the
	// one Codex asked beside the one that goes. The fallbacks are held as
	// each is asked (serve)
	effortAsked := ""
	if r.Method == http.MethodPost && (rest == "/responses" || rest == "/responses/compact") && !access.Caller(r.Context()).Efforts.Open() {
		effortAsked = requestEffort(provider.Responses, body)
		body = s.codexWithinKeyLevels(r.Context(), on, body)
	}
	// a turn Codex asked on another model, a routing group's name say, and
	// magpie put on this one: its metadata names the model that goes, as
	// on an account's. One on the model Codex asked for goes as it came.
	moved := ""
	if base == provider.CodexBase {
		if strings.HasPrefix(rest, "/images/") {
			moved = modelOf(body) // for a chat on one of magpie's names
		} else if asked, sent := codexAskedOf(r.Context()), modelOf(body); asked != "" && asked != sent {
			moved, body = sent, withTurnModel(body, sent)
		}
	}
	u := base + rest
	if r.URL.RawQuery != "" {
		u += "?" + r.URL.RawQuery
	}
	streams := streamOf(body)
	// a turn goes in the Routing view's live trace as the others do, to
	// the one it can go to: Codex's own sign-in, or its key
	var tr *Route
	// where the try now going spent its time (TryNet): the request goes
	// out through magpie's own client, as a routed try's does, so the
	// Routing page says whose time a slow turn was here too
	nt := &netTrace{}
	first := firstToken{start: start} // the reply's first tokens (#196), counted as ms are
	metadata := requestSessionMetadata(r.Header, body)
	kind := requestCallKind(r.Header, metadata)
	var titleReply capturedBody // bounded; ordinary streams incur no copy
	captureTitle := false
	effort := "" // the reasoning Codex asked for, which goes on as it is but for a key's levels
	var res *http.Response
	var refusal []byte // what OpenAI said, of a request it turned away
	caller := callerOf(r)
	var tier string
	var tries int
	model := modelOf(body)
	id, account := codexServed(base, r.Header, on)
	target := usageTarget{provider: id, host: provider.HostOf(base), model: model, account: account, endpoint: r.URL.Path}
	newCall := func(at time.Time, status int, msg string) Call {
		return Call{Route: routeOf(tr), Time: at, From: provider.Responses, To: provider.Responses, Model: model,
			Provider: "openai", Agent: caller.agent, Via: caller.via, Kind: kind, Status: status,
			Millis: time.Since(at).Milliseconds(), Error: msg, headers: headerLogOf(r.Context())}
	}
	rowFor := func(call *Call, attempts int) usage.Record {
		rec := call.usageRecord(target, attempts)
		rec.Effort = effort
		rec.TierAsked, rec.TierSent = tier, tier
		return rec
	}
	var finishRoute func(*Call)
	var sentPrompt *Prompt // what the body was made of, read at end (upParts)
	var live *liveRow      // the reply counted as it reaches Codex (live.go)
	took := false          // the backend took the turn (estimateUnsaid)
	if rest == "/responses" {
		imageProvider := ""
		if !apiKey(r.Header) {
			imageProvider = "codex"
		}
		who := "Codex's own sign-in"
		if base == codexAPIBase {
			who = "Codex's API key"
		}
		effort = requestEffort(provider.Responses, body)
		keepAsked(r.Context(), cmp.Or(effortAsked, effort), streams)
		// the service tier the body goes out at, on the route and on each
		// of its tries as the accounts loop's tries say it, so the Routing
		// page's row tells a /fast turn (priority) apart (Anotiaww on X)
		tier = bodyTier(provider.Responses, body)
		seat := Weighed{ID: "codex", Provider: "openai", Name: "OpenAI", Icon: "openai", Who: who, Kind: "account", Agent: "codex", Model: model}
		// whose sign-in it is, for the Routing page to find the account's
		// card on the Usage page by: what is left of it
		seat.User = target.account
		link := s.titlePrompts.observe(r, body, metadata, kind, start)
		captureTitle = link != nil && isTitleKind(kind)
		// the window Codex holds the conversation to, not models.dev's
		// for the id, which is OpenAI's API's (netube on Discord: 922K
		// on Routing for a Codex Plus account's 272K), known as the turn
		// goes out (livePrompt)
		user := ""
		if on != nil && on.Account != nil {
			user = on.Account.User
		}
		window := cmp.Or(provider.CodexWindow(user, model), catalog.ContextOf(model))
		tr = s.trace.beginFor(r, Route{window: window, dirOf: dirOf(provider.Responses, body), imageTurn: drawingTurnID(metadata.Turn), imageCaller: drawingCallerKey(r, caller.agent), imageProvider: imageProvider, TitleLink: link, Time: start, Agent: caller.agent, Session: sessionOf(r.Header), Conv: convOf(r.Header, caller.agent, body, body), ParentSession: titleParentSession(r.Header, metadata, kind), Kind: kind, Model: model, Effort: effort, Tier: tier, Provider: "openai",
			Order: []Weighed{seat}, Tries: []Try{{ID: seat.ID, Model: model, Effort: effort, Tier: tier, Start: start}}})
		first.onFirst = s.trace.firstContent(tr)
		live = liveBegin(inflightOf(r.Context()), model, provider.Responses)
		live.routed("openai", model)
		promptRead := s.inspectPrompt(tr, provider.Responses, body)
		finishRoute = func(call *Call) {
			status, msg, u := call.Status, call.Error, &call.Usage
			tokens := u.Input + u.Output + u.CacheRead + u.CacheWrite
			ms := time.Since(start).Milliseconds()
			ttft, text := first.ms()
			replyDigest := ""
			if captureTitle && status < 400 && msg == "" && !titleReply.truncated {
				replyDigest = titleReplyDigest(titleReply.bytes())
			}
			prompt := promptRead() // outside the trace's lock, which reading it takes
			sentPrompt = prompt
			swapped, routed := u.resolveModel(r.Context(), target.provider, model, "")
			s.trace.update(tr, func(t *Route) {
				// what masking took: magpie's own time isn't split here
				tries = len(t.Tries)
				try := &t.Tries[tries-1]
				try.Done, try.Status, try.Millis, try.Error = true, status, time.Since(try.Start).Milliseconds(), msg
				before := try.Start.Sub(start).Milliseconds()
				fromTry := func(ms int64) int64 {
					if ms <= 0 {
						return 0 // none came
					}
					return max(ms-before, 1)
				}
				try.TTFT, try.FirstText = fromTry(ttft), fromTry(text)
				// its first reasoning, or when it went to the vendor if the
				// stream didn't show it being written (reasonedFrom)
				written := nt.written()
				sentAt := written.sentAt(try.Start)
				target.offset = sentAt.Sub(start)
				try.FirstReasoning = first.reasonedFrom(try.Start, sentAt, u.Reasoning)
				try.Net = written.timing(try.Start, 0)
				t.ReasoningHidden = first.hidesReasoning(provider.Responses, u.Reasoning)
				try.ReasoningHidden = t.ReasoningHidden
				t.Done, t.Status, t.Error, t.Millis, t.Tokens = true, status, msg, ms, tokens
				if t.TitleLink != nil && isTitleKind(kind) && status < 400 && msg == "" && !titleReply.truncated {
					link := *t.TitleLink
					link.Reply = replyDigest
					t.TitleLink = &link
				}
				t.Output, t.Reasoning, t.TTFT, t.FirstText = u.Output, u.Reasoning, ttft, text
				t.FirstReasoning = first.reasonedFrom(start, sentAt, u.Reasoning)
				flow := first.flowFor(u.Reasoning)
				t.Flow, try.Flow = flow, flow
				// what the reply said it ran at; the ChatGPT backend's
				// "auto"/"default" tell nothing (servedTierAt)
				try.TierServed = u.Tier
				try.Served, try.Swapped, try.Routed = u.Served, swapped, routed
				t.Served, t.Swapped, t.Routed = u.Served, swapped, routed
				t.Usage = routeUsage(target, try, *u)
				if prompt != nil {
					t.Prompt = prompt.calibrated(promptCounted(t.Usage), window)
				}
			})
		}
	}
	finish := func(call *Call) {
		if tr != nil {
			finishRoute(call)
		}
		s.record(*call)
		rec := rowFor(call, tries)
		if res != nil {
			rec.RequestID = requestID(res.Header)
		}
		estimateUnsaid(&rec, took, live.content, func() *Prompt { return sentPrompt })
		recordTraffic(r, &rec, sentPrompt)
		appendUsageWith(r, rec, rowExtra(r, rec))
	}
	recordFailure := func(status int, msg string) {
		call := newCall(start, status, msg)
		call.Usage.ErrType = provider.ErrorType(refusal)
		finish(&call)
	}
	began := start
	var sniff *usageSniffer
	// how the last try's reply ended, for the log of one that ended early
	// (codexEndedEarly): the read of OpenAI's that failed, the write to
	// the client that did, and the bytes it was passed
	var readErr, writeErr error
	var passed int64
	traced := nt.track(r.Context())
	// through the model's own proxy, when the user gave it one
	ctx := traced
	if on != nil {
		ctx = on.Via(provider.WithModel(traced, on.ID, model))
	}
	req, err := http.NewRequestWithContext(ctx, r.Method, u, bytes.NewReader(body))
	if err != nil {
		writeError(w, provider.Responses, 502, err.Error())
		recordFailure(502, err.Error())
		return
	}
	copyHeaders(req.Header, r.Header)
	provider.CodexTurnModelHeader(req.Header, rest, moved)
	// Orca's Codex as the Codex TUI, when the user asked for it
	orcaAsTUI(req.Header)
	if on != nil {
		// the account's own token and id in place of the sign-in's;
		// what Codex said it takes back stays as it said it
		accept := req.Header.Values("Accept")
		if err := on.Sign(ctx, req, provider.Responses, body); err != nil {
			msg := codexWho(refusalNames(access.Caller(r.Context())), "", on) + ": " + err.Error()
			writeError(w, provider.Responses, 502, msg)
			recordFailure(502, msg)
			return
		}
		// a sign-in its vendor revoked isn't sent again (#1793)
		if why, ok := provider.RevokedSignIn(on.Account, req); ok {
			writeError(w, provider.Responses, 401, why)
			recordFailure(401, why)
			return
		}
		req.Header.Del("Accept")
		for _, v := range accept {
			req.Header.Add("Accept", v)
		}
		// what holds for the sign-in's account alone stays with
		// the sign-in, as in codexHeader: its plan's allowance
		// used up, its turn's routing, its workspace residency
		for _, k := range []string{"x-openai-codex-luna-reserve", "x-codex-turn-state", "x-openai-account-routing-override"} {
			req.Header.Del(k)
		}
	}
	if rest == "/responses" && base == provider.CodexBase {
		// the model and tier the turn goes at, which magpie may
		// have changed from Codex's (codexTiered,
		// codexTierTakenOut), as Codex says them
		provider.CodexRoutingHint(req.Header, body)
	}
	// the cookies the account's replies set (codex_cookies.go)
	cookieAcct := ""
	if acct, ok := codexRelayedAccount(base, r.Header, on); ok {
		cookieAcct = codexTurnAccount(acct, req.Header)
	}
	sendCodexCookies(req, cookieAcct)
	// left to the transport, the reply comes back plain for the usage in it
	req.Header.Del("Accept-Encoding")
	// a turn to ChatGPT goes zstd-compressed again, as Codex sent it
	// before magpie read it (ylorn on X); an API key's goes plain
	sent := provider.CodexCompressed(req, body)
	// counted for the request's ledger row, as forwardOnce's are (#4456)
	res, err = measuredSend(r.Context(), s.client.Do, req, sent, len(body))
	if err == nil {
		heardCodexCookies(cookieAcct, req, res)
	}
	if err != nil {
		msg := "OpenAI: " + err.Error()
		if rest == "/responses" {
			msg = codexUnreached(model, err)
			took = r.Context().Err() != nil && !nt.written().last.wrote.IsZero()
		}
		writeError(w, provider.Responses, 502, msg)
		recordFailure(502, msg)
		return
	}
	if on != nil {
		// one of magpie's accounts: a revoked sign-in shows on its
		// row, to sign in again (#1793)
		noteSignIn(ctx, on.Account, req, res)
	}
	if rest == "/responses" && res.StatusCode == http.StatusTooManyRequests {
		if acct, ok := codexRelayedAccount(base, r.Header, on); ok {
			// what the refusal says of the account's credits, for
			// asking again on them below (heardCodexCredits)
			heardCodexCredits(acct, res.Header)
		}
	}
	if rest == "/images/generations" || rest == "/images/edits" {
		if acct, ok := codexRelayedAccount(base, r.Header, on); ok {
			// Codex's own drawing, relayed: the image window its reply
			// tells is the account's image row (#6412)
			heardCodexImage(acct, res.Header)
		}
	}
	if rest == "/responses" {
		if acct, ok := codexRelayedAccount(base, r.Header, on); ok {
			// the windows the reply tells of the account it went out on
			// are kept as its usage, and a full one has it read again at
			// once, as a turn served through magpie's accounts has: with
			// Codex's sign-in the only account, every turn comes this way,
			// and the Codex app was moved off a used-up account only at
			// the next look, minutes on, Send greyed until it was
			// restarted (unsplashz on Discord)
			heardCodexLimits(r.Context(), acct, res)
		}
		// a web page or nothing at all, served 200, is the 502 it stands
		// for (#1012)
		res = notAnAPIReply(res, "OpenAI: ")
	}
	defer res.Body.Close()
	out := w
	relayHeaders(out.Header(), res, hopHeader)
	// the model the backend ran it on, said only when it isn't the
	// one magpie sent: one magpie moved the turn to is no flag on
	// the account (backendMovedTo)
	servedOnlyMoved(out.Header(), codexAskedOf(r.Context()), model)
	// and in the stream's events (served_events.go)
	codexEventsOnlyMoved(res, codexAskedOf(r.Context()), model)
	if r.Method == http.MethodPost && rest == "/responses" && streams && base == provider.CodexBase && res.StatusCode < 400 && res.Header.Get("Content-Type") == "" {
		// the ChatGPT backend (and codexSocket over it) streams without
		// saying so. Without this header socketTurnWriter buffers the stream and returns 502
		// (WaiooT on X)
		out.Header().Set("Content-Type", "text/event-stream")
	}
	if res.StatusCode < 400 && strings.Contains(out.Header().Get("Content-Type"), "event-stream") {
		if out.Header().Get("Cache-Control") == "" {
			out.Header().Set("Cache-Control", "no-cache")
		}
		if out.Header().Get("X-Accel-Buffering") == "" {
			out.Header().Set("X-Accel-Buffering", "no")
		}
	}
	s.Agents.modelsEtag(r.Context(), out.Header())
	out.WriteHeader(res.StatusCode)
	if rest == "/responses" {
		ct := res.Header.Get("Content-Type")
		if ct == "" && streams { // the ChatGPT backend streams without saying so
			ct = "text/event-stream"
		}
		sniff = newSniffer(provider.Responses, ct)
	}
	f, _ := out.(http.Flusher)
	buf := make([]byte, 32<<10)
	for {
		n, err := res.Body.Read(buf)
		if err != nil && err != io.EOF {
			readErr = err
		}
		if n > 0 {
			if captureTitle {
				titleReply.add(buf[:n])
			}
			if sniff != nil {
				sniff.write(buf[:n])
				first.see(buf[:n])
			}
			if res.StatusCode >= 400 && len(refusal) < 8<<10 {
				refusal = append(refusal, buf[:n]...)
			}
			m, werr := out.Write(buf[:n])
			passed += int64(m)
			live.observe(buf[:m])
			if werr != nil {
				writeErr = werr
				break
			}
			if f != nil {
				f.Flush()
			}
		}
		if err != nil || sniff != nil && sniff.sse && sniff.failed != "" && res.StatusCode < 400 {
			break
		}
	}
	if sniff == nil {
		if res.StatusCode >= 400 {
			recordFailure(res.StatusCode, provider.APIError(refusal, res.Status))
		}
		return
	}
	call := newCall(start, res.StatusCode, "")
	call.TTFT, call.FirstText = first.ms()
	// the ChatGPT backend's own reply: no plugin's marks to believe
	uu := &call.Usage
	uu.add(sniff.usage().saidBy(provider.Provider{ID: "openai"}))
	call.FirstReasoning = first.reasonedFrom(start, nt.written().sentAt(began), uu.Reasoning)
	call.ReasoningHidden = first.hidesReasoning(provider.Responses, uu.Reasoning)
	uu.Tier = servedTierAt(provider.HostOf(base), uu.Tier)
	call.Flow = first.flowFor(uu.Reasoning)
	if res.StatusCode >= 400 {
		// its words, the status in front when it said none: the log and
		// the Routing view show why, not just that
		call.Error = provider.APIError(refusal, res.Status)
		call.Usage.ErrType = provider.ErrorType(refusal)
	} else if r.Context().Err() != nil && !sniff.whole() {
		// Codex went away mid-reply (Esc, a closed window): nobody
		// failed, and the row says it was canceled, as a routed turn's
		// does, not a clean 200 (#4866)
		call.Status, call.Error = canceled(r.Context())
	} else if sniff.failed != "" {
		// the backend's response.failed (or error event) under a 200:
		// what it said, as serve tells a routed reply's (#4866)
		call.Error = sniff.failed
	} else if said := codexStreamCut(res, sniff, began, r.Context()); said != "" {
		// the stream's bytes stopped mid-reply, no failure said and no
		// last event reached: the client still there hears it as the
		// stream's failure, not a bare EOF to puzzle over, and the row
		// says why instead of a clean 200 with no usage (#3377)
		call.Status, call.Error = http.StatusBadGateway, said
		tail := sniff.resp
		tail.model = cmp.Or(tail.model, call.Model)
		w.Write(append([]byte("\n\n"), streamFailureAt(provider.Responses, said, tail)...))
	}
	if line := codexEndedEarly(res, sniff, call.Model, caller.agent, began, passed, readErr, writeErr, r.Context()); line != "" {
		log.Print(line)
	}
	live.finish(call.Status >= 400, uu.Output)
	took = res.StatusCode < 400 && sniff.failed == "" && (call.Error == "" || r.Context().Err() != nil)
	finish(&call)
}

// pickedKey marks a request whose model magpie put a provider on
// (codexAccounts' codex/<model>), the client having asked it bare.
type pickedKey struct{}

func providerPicked(r *http.Request) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), pickedKey{}, true))
}

// candsWithout is cands and pl without the candidates own reports, each
// list of the plan kept in step with its weights.
func candsWithout(cands []candidate, pl planned, own func(*candidate) bool) ([]candidate, planned) {
	if someOf(cands, own) {
		var kept []candidate
		var order []Weighed
		for i := range cands {
			if !own(&cands[i]) {
				kept = append(kept, cands[i:i+1]...)
				if i < len(pl.order) {
					order = append(order, pl.order[i:i+1]...)
				}
			}
		}
		cands, pl.order = kept, order
	} else {
		// nearly every request: the lists as they are, a candidate being
		// some 3 KB
		n := min(len(cands), len(pl.order))
		cands, pl.order = slices.Clip(cands), pl.order[:n:n]
	}
	pl.held = lessThose(pl.held, own)
	pl.capped = lessThose(pl.capped, own)
	var unlisted []candidate
	var unlistedW []Weighed
	for i := range pl.unlisted {
		if !own(&pl.unlisted[i]) {
			unlisted = append(unlisted, pl.unlisted[i:i+1]...)
			unlistedW = append(unlistedW, pl.unlistedW[i:i+1]...)
		}
	}
	pl.unlisted, pl.unlistedW = unlisted, unlistedW
	return cands, pl
}

// codexServed is who a relay through codexUpstreamOn is recorded as.
// Codex's own ChatGPT sign-in is the codex account, and a compaction
// signed by another of its accounts (compactOn) is that account, so the
// account card's window counts the call. A call sent to OpenAI's API
// with Codex's key stays openai with no account. With no sign-in to
// name, or a request whose chatgpt-account-id isn't the sign-in's, it
// stays openai too, rather than a codex row that names the wrong account.
// Rows already written are not rewritten.
func codexServed(base string, h http.Header, on *provider.Provider) (id, account string) {
	p, ok := codexRelayedAccount(base, h, on)
	if !ok {
		return "openai", ""
	}
	return p.ID, p.Account.User
}

// codexRelayedAccount is the ChatGPT account of magpie's that a relay
// through codexUpstreamOn went out on: the one it was signed with (on),
// or Codex's own sign-in when the request names it; false for a call to
// OpenAI's API, or one signed by an account magpie doesn't have.
func codexRelayedAccount(base string, h http.Header, on *provider.Provider) (provider.Provider, bool) {
	if base != provider.CodexBase || apiKey(h) {
		return provider.Provider{}, false
	}
	if on != nil && on.Account != nil && on.Account.User != "" {
		return *on, true
	}
	// the token went out as Codex sent it: it is the sign-in magpie reads
	// only when it names the same ChatGPT account. A Codex under
	// another CODEX_HOME signs with its own, which isn't named here
	if acct := h.Get("chatgpt-account-id"); acct != "" && acct != provider.CodexSignedInAccount() {
		return provider.Provider{}, false
	}
	p, err := provider.Find("codex")
	if err != nil || p.Account == nil || p.Account.User == "" {
		return provider.Provider{}, false
	}
	return *p, true
}

// codexUnreached says why a model of Codex's own failed with 502: OpenAI,
// where it goes with Codex's own sign-in, couldn't be reached — often from
// a Codex whose only sign-in is a relay's key, whose own models it still
// lists (#322) — and what to do about it.
func codexUnreached(model string, err error) string {
	return "OpenAI can't be reached (" + err.Error() + "). " + model + " is one of Codex's own models, " +
		"which goes to OpenAI with Codex's own sign-in: pick one of MegaPie's models in Codex " +
		"(provider/model, or set it in MegaPie's Agents view), or let Codex reach OpenAI"
}

// codexWho names who a request relayed to OpenAI went to: Codex's own
// sign-in, its API key, or one of magpie's ChatGPT accounts (on).
func codexWho(names *quotaScope, base string, on *provider.Provider) string {
	switch {
	case on != nil && on.Account != nil && on.Account.User != "" && names.names(on.ID, on.AccountID()):
		return "OpenAI (" + on.AccountShown(on.Account.User) + ")"
	case base == codexAPIBase:
		return "OpenAI's API"
	}
	return "OpenAI"
}

// codexStreamCut says when a relayed stream was cut mid-reply: an SSE reply
// whose bytes stopped with no failure said and no last event reached, its
// client still there to hear of it. Left alone the reply just ends: Codex
// read a bare EOF, "stream disconnected before completion", and the row
// recorded a clean 200 with nothing of why — every reply the ChatGPT
// backend cut about two minutes in said nothing else for days (#3377).
// The text carries how long the stream had gone, so a cut's fixed shape
// shows in the log.
func codexStreamCut(res *http.Response, sniff *usageSniffer, began time.Time, ctx context.Context) string {
	if res.StatusCode >= 400 || !sniff.sse || sniff.failed != "" || sniff.whole() || ctx.Err() != nil {
		return ""
	}
	return "OpenAI closed the stream " + time.Since(began).Round(time.Second).String() + " into the reply, " +
		"before its last event: response.completed never came, and the usage with it. " +
		"The reply is lost, and asking again sends the turn whole"
}

// codexEndedEarly is the app.log line of a relayed Codex stream that
// ended before its last event, "" for one that came whole or failed with
// a status: which side ended it, and how. Codex says only what its HTTP
// client says of a connection that broke under a reply, "error decoding
// response body" (reqwest's words for any failed read of a body), so the
// log tells a reply OpenAI broke off (its read's error, or a clean end
// before response.completed) from a client that went away or couldn't be
// written to (wjh66 on Discord: "reconnecting 5/5", then that error, and
// nothing in app.log).
func codexEndedEarly(res *http.Response, sniff *usageSniffer, model, agent string, began time.Time, passed int64, readErr, writeErr error, ctx context.Context) string {
	if res == nil || sniff == nil || res.StatusCode >= 400 {
		return ""
	}
	if sniff.sse && sniff.whole() {
		return ""
	}
	// a body not a stream's has no last event to miss: only a read or a
	// write that failed, or a client gone, ended it early
	if !sniff.sse && readErr == nil && writeErr == nil && ctx.Err() == nil {
		return ""
	}
	agent = cmp.Or(agent, "the client")
	upstream := "OpenAI ended the stream"
	if readErr != nil {
		upstream = "reading OpenAI's stream failed (" + readErr.Error() + ")"
	}
	var client string
	switch {
	case writeErr != nil:
		client = "writing to " + agent + " failed (" + writeErr.Error() + ")"
	case ctx.Err() != nil:
		client = agent + " went away (" + context.Cause(ctx).Error() + ")"
	case sniff.failed != "":
		client = agent + " was passed OpenAI's failure"
	default:
		client = agent + " was told it as response.failed"
	}
	before := "before its last event"
	if !sniff.sse {
		before = "before its end"
	}
	return fmt.Sprintf("gateway: codex: the reply of %s ended %s in, %s, %d bytes passed on: %s; %s",
		cmp.Or(model, "(no model)"), time.Since(began).Round(time.Millisecond), before, passed, upstream, client)
}

// routeOf is the id of the route a Codex relay opened, so the call it
// records is the one the Routing page's "Request and response" opens (#2481);
// 0 for a compaction, which opens none.
func routeOf(tr *Route) int64 {
	if tr == nil {
		return 0
	}
	return tr.ID
}

// apiKey reports whether Codex signed in with an API key rather than a
// ChatGPT account.
func apiKey(h http.Header) bool {
	return strings.HasPrefix(strings.TrimPrefix(h.Get("Authorization"), "Bearer "), "sk-")
}

// codexHeader is one of the headers Codex tells the ChatGPT backend about
// a request by, which go on with it when a pool account signs it as they
// do when Codex's own sign-in does (codexUpstream): x-openai-subagent (a
// guardian review, a thread's title, memories, a compaction…), the turn's
// x-codex-turn-metadata, its installation, window and parent thread, and
// the session. Never a sign-in: the account's own goes in its place, and
// Codex's device attestation is its own sign-in's. Nor what holds for
// Codex's own account alone: x-openai-codex-luna-reserve, which says its
// plan's allowance is used up (another account's may not be),
// x-codex-turn-state, the backend's routing of the turn for that account,
// and x-openai-account-routing-override, the data residency of its
// workspace (codex-rs sends it for "us" and "us_cr"), which a pool
// account's workspace may not have (#9325).
func codexHeader(k string) bool {
	k = strings.ToLower(k)
	if strings.Contains(k, "authorization") || k == "x-oai-attestation" ||
		k == "x-openai-codex-luna-reserve" || k == "x-codex-turn-state" ||
		k == "x-openai-account-routing-override" {
		return false
	}
	switch k {
	case "session-id", "thread-id", "session_id", "conversation_id", "x-client-request-id", "version":
		return true
	}
	return strings.HasPrefix(k, "x-openai-") || strings.HasPrefix(k, "x-codex-")
}

// callKind is what an agent made a call for when it isn't a turn of the
// conversation, as Codex names it in x-openai-subagent: "guardian" (auto
// review of an approval), "review", "compact", "memory_consolidation",
// "thread_title", "collab_spawn"… A turn Codex sends on Luna Reserve, once
// the plan's own allowance is used up, is "luna_reserve". A call Codex
// makes on a hidden thread of its own goes without x-openai-subagent: its
// x-codex-turn-metadata names the thread's source instead — "thread_title"
// for the title of a new chat (#314), "guardian_review". A web search
// magpie runs for a model that can't search is "web_search", and an advisor
// call magpie runs for Claude Code's advisor tool "advisor". DSH marks its
// compaction with x-deepseek-harness-compact: "compact" too.
func callKind(h http.Header) string {
	v := strings.TrimSpace(h.Get("X-Openai-Subagent"))
	if v == "" && h.Get("X-Openai-Memgen-Request") != "" {
		v = "memgen"
	}
	if v == "" {
		v = threadSource(h.Get("X-Codex-Turn-Metadata"))
	}
	if v == "" && dshCompacts(h) {
		v = KindCompact // DSH's compaction of its context
	}
	if v == "" && h.Get("User-Agent") == VisionAgent {
		v = "vision"
	}
	if v == "" && h.Get("User-Agent") == RouterAgent {
		v = "routing" // a decision model asked, or an older magpie's classifier (#1839)
	}
	if v == "" && h.Get("User-Agent") == AdvisorAgent {
		v = usage.KindAdvisor // Claude Code's advisor, run by magpie (advise)
	}
	if v == "" && h.Get("User-Agent") == ActionCheckAgent {
		v = usage.KindAutoMode // a Claude Code action checked by the user's model (claudeCheck)
	}
	if v == "" && h.Get("User-Agent") == TranslateAgent {
		v = usage.KindTranslate // the listings' translation (internal/gui)
	}
	if v == "" && h.Get("X-Openai-Codex-Luna-Reserve") != "" {
		v = "luna_reserve"
	}
	if len(v) > 40 {
		v = v[:40]
	}
	return v
}

// threadSource is the source Codex's turn metadata gives the thread a call
// was made on, when that isn't the user's conversation or a subagent's
// (which x-openai-subagent names): a feature's own thread, as Codex's
// ThreadSource has it — "thread_title", "guardian_review",
// "memory_consolidation".
func threadSource(meta string) string {
	if !strings.Contains(meta, "thread_source") {
		return ""
	}
	var m struct {
		Source string `json:"thread_source"`
	}
	if json.Unmarshal([]byte(meta), &m) != nil {
		return ""
	}
	switch s := strings.TrimSpace(m.Source); s {
	case "", "user", "subagent":
		return ""
	default:
		return s
	}
}

func copyHeaders(dst, src http.Header) {
	for k, vs := range src {
		// what a proxy in front of magpie says of the caller isn't the
		// ChatGPT backend's (proxyIdentity)
		if !hopHeader(k) && !proxyIdentity(k) && http.CanonicalHeaderKey(k) != "Host" && http.CanonicalHeaderKey(k) != AccountHeader {
			dst[k] = vs
		}
	}
}

// codexModelsWait is how long the ChatGPT backend is given for its model
// list. Codex gives the whole request 5 s (MODELS_REFRESH_TIMEOUT in its
// models endpoint) and then keeps the list it was built with, magpie's
// models nowhere in it; a backend slow to answer, or not reachable at all
// on a network that drops chatgpt.com's packets rather than refusing
// them, held magpie's answer past that (#539). A var so tests can say.
var codexModelsWait = 3 * time.Second

// codexListFor is how long the backend's list is handed out again without
// asking it; past that it is still handed out at once while it is asked
// again (#3734). A var so tests can say.
var codexListFor = time.Minute

// codexListFetch bounds one ask of the backend, which goes on past
// codexModelsWait for the callers after.
const codexListFetch = 30 * time.Second

// codexLists is the backend's last list for each sign-in. Twenty Codex
// app-servers asked it at once, each on its own and each given up at
// codexModelsWait, so a backend slower than that never got a list through
// and Codex fell back to its own metadata, without tool_search for
// magpie's groups, and inlined every Apps tool: ~500K tokens a turn
// (#3734, 1,906 timeouts in a day).
var codexLists = struct {
	sync.Mutex
	at map[string]*codexListed
	// asking is the asks going, for tests to wait on
	asking sync.WaitGroup
}{at: map[string]*codexListed{}}

type codexListed struct {
	body []byte // the list as the backend said it, nil for none yet
	etag string
	got  time.Time
	// deny is a 401 or 403 the last ask got, Codex's to see
	deny     *http.Response
	denyBody []byte
	// asked is closed when the ask going ends; nil when none is
	asked chan struct{}
}

// codexListKey is whose list it is: the backend's, the account's (a
// token renewed is the same account), the version Codex says.
func codexListKey(r *http.Request) string {
	who := r.Header.Get("chatgpt-account-id")
	if who == "" {
		who = r.Header.Get("Authorization")
	}
	return provider.CodexBase + "\x00" + who + "\x00" + r.URL.RawQuery
}

// codexBackendList is the backend's model list for r's sign-in: the last
// one asked when it is fresh, or at once while it is asked again; else
// what an ask brings within codexModelsWait. One ask at a time for each
// sign-in, whoever is waiting on it. body is nil when there is none;
// deny, when the backend refused the sign-in.
func (s *Server) codexBackendList(r *http.Request) (body []byte, etag string, deny *http.Response, denyBody []byte) {
	key := codexListKey(r)
	codexLists.Lock()
	e := codexLists.at[key]
	if e == nil {
		e = &codexListed{}
		codexLists.at[key] = e
	}
	if e.body != nil && time.Since(e.got) < codexListFor {
		defer codexLists.Unlock()
		return e.body, e.etag, nil, nil
	}
	if e.asked == nil {
		// a refusal an ask before had is no answer for this one
		e.asked, e.deny, e.denyBody = make(chan struct{}), nil, nil
		codexLists.asking.Add(1)
		go s.askCodexList(r.Context(), r.Header.Clone(), r.URL.RawQuery, e, e.asked)
	}
	asked, stale := e.asked, e.body != nil
	codexLists.Unlock()
	if !stale {
		t := time.NewTimer(codexModelsWait)
		select {
		case <-asked:
		case <-t.C:
		case <-r.Context().Done():
		}
		t.Stop()
	}
	codexLists.Lock()
	defer codexLists.Unlock()
	return e.body, e.etag, e.deny, e.denyBody
}

// askCodexList asks the backend for its list into e, past the request
// that started it, and closes done.
func (s *Server) askCodexList(rctx context.Context, h http.Header, query string, e *codexListed, done chan struct{}) {
	defer codexLists.asking.Done()
	var body, denyBody []byte
	var etag string
	var deny *http.Response
	defer func() {
		codexLists.Lock()
		if body != nil {
			e.body, e.etag, e.got, e.deny, e.denyBody = body, etag, time.Now(), nil, nil
		} else if deny != nil {
			// a sign-in to renew: the next caller waits on the backend
			// again and sees it, nothing stale handed out meanwhile
			e.body, e.deny, e.denyBody = nil, deny, denyBody
		}
		e.asked = nil
		codexLists.Unlock()
		close(done)
	}()
	u := provider.CodexBase + "/models"
	if query != "" {
		u += "?" + query
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(rctx), codexListFetch)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return
	}
	copyHeaders(req.Header, h)
	orcaAsTUI(req.Header)
	// the whole list, shared by every caller, whatever one of them had
	for _, k := range []string{"Accept-Encoding", "If-None-Match", "If-Modified-Since"} {
		req.Header.Del(k)
	}
	res, err := s.client.Do(req)
	if err != nil {
		return
	}
	b, _ := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	res.Body.Close()
	var list struct {
		Models []any `json:"models"`
	}
	if res.StatusCode < 300 && json.Unmarshal(b, &list) == nil && list.Models != nil {
		body, etag = b, res.Header.Get("ETag")
	} else if res.StatusCode == 401 || res.StatusCode == 403 {
		deny, denyBody = &http.Response{StatusCode: res.StatusCode, Header: res.Header}, b
	}
}

// codexListAuth keeps the client's ChatGPT sign-in apart from the gateway
// key identifyCaller replaces with its internal token (#5197).
type codexListAuth struct{}

func keepCodexListAuth(r *http.Request, identified bool) *http.Request {
	models := r.Method == http.MethodGet && r.URL.Path == CodexPath+"/models"
	turn := r.Method == http.MethodPost && r.URL.Path == CodexPath+"/responses"
	if !models && !turn {
		return r
	}
	auth := ""
	if identified {
		auth = r.Header.Get("Authorization")
	}
	a := strings.TrimSpace(auth)
	if len(a) <= 7 || !strings.EqualFold(a[:7], "Bearer ") {
		auth = ""
	} else {
		token := strings.TrimSpace(a[7:])
		if _, own := OwnToken(token); token == "" || own || access.Named(token) || access.Default(token) {
			auth = ""
		}
	}
	return r.WithContext(context.WithValue(r.Context(), codexListAuth{}, auth))
}

// codexModels is the ChatGPT backend's model list for this sign-in, with
// magpie's models after it. Should the backend not answer, or not in
// time, Codex's last list of its own stands in.
func (s *Server) codexModels(w http.ResponseWriter, r *http.Request) {
	if auth, kept := r.Context().Value(codexListAuth{}).(string); kept {
		if auth == "" {
			writeError(w, provider.Responses, http.StatusUnauthorized, "a ChatGPT sign-in is required for the Codex backend model list")
			return
		}
		// Both the cache key and the backend ask use the client's sign-in,
		// after the gateway's guards have judged its key. No gateway key
		// or internal token belongs in the request to ChatGPT.
		r = r.Clone(r.Context())
		r.Header.Set("Authorization", auth)
		for _, h := range []string{"x-api-key", "x-goog-api-key", "x-openai-actor-authorization"} {
			r.Header.Del(h)
		}
		if q := r.URL.Query(); q.Has("key") {
			q.Del("key")
			r.URL.RawQuery = q.Encode()
		}
	}
	var own []any
	body, etag, deny, denyBody := s.codexBackendList(r)
	// A sign-in the backend calls revoked (401 token_revoked, "Encountered
	// invalidated oauth token", provider.SignInRevoked) is answered as a
	// backend that didn't answer: Codex's last list of its own, magpie's
	// models after it. Passed through, Codex tried one refresh, which
	// fails for good for such a sign-in (openai/codex login/src/auth/
	// manager.rs: refresh_token_expired, _reused, _invalidated), and kept
	// its bundled list, so magpie's models were gone from the picker until
	// the user signed in again (jjt on Discord, #4308). Nothing is kept of
	// it: the next ask goes to the backend again, so a sign-in made again
	// has its list at once, and Codex still learns of the dead sign-in on
	// a turn of its own models, whose 401 goes to it as it came. Any other
	// 401 or 403 ("token expired", for a refresh to mend) is Codex's to see.
	if deny != nil && provider.SignInRevoked(deny.StatusCode, denyBody) {
		deny, body, etag = nil, nil, ""
	}
	if deny != nil {
		// a sign-in to renew is Codex's to see
		w.Header().Set("Content-Type", deny.Header.Get("Content-Type"))
		w.WriteHeader(deny.StatusCode)
		w.Write(denyBody)
		return
	}
	if body != nil {
		// each caller's own copy: what follows writes into the entries
		var list struct {
			Models []any `json:"models"`
		}
		json.Unmarshal(body, &list)
		own = list.Models
	}
	// what follows reads the providers seven times over (the catalog, the
	// codex provider's picks and windows, the list's tag): held, they are
	// built once, where each build read every agent's sign-in, keychain
	// items among them, and together held the answer past Codex's 5 s (#746)
	defer provider.Hold()()
	cached := own == nil
	if cached {
		own = codexcat.CacheEntries()
	}
	// audio said only to a Codex that knows the word, by the version it
	// asks as (codexcat.TakesAudio)
	all := s.Agents.codexMerged(own, cached, codexcat.TakesAudio(r.URL.Query().Get("client_version")))
	// and to a gateway key, the levels it may use alone
	codexcat.Within(all, access.Caller(r.Context()).Efforts)
	// the list is the backend's and magpie's, and so is its ETag
	w.Header().Set("ETag", codexcat.WithTag(etag, levelsTag(r.Context(), s.Agents.codexListTag())))
	writeJSON(w, 200, map[string]any{"models": all})
}

// codexMerged is the list magpie hands a Codex beside its ChatGPT sign-in:
// own, the backend's entries (cached when they are Codex's last list, not
// the backend's answer), as the user narrowed and set them on the codex
// provider, with magpie's models after them. The entries are written into.
// audio says the Codex reading it knows "audio" as an input kind
// (codexcat.TakesAudio).
func (clients *Agents) codexMerged(own []any, cached, audio bool) []any {
	defer provider.Hold()()
	// the slugs the sign-in's list has, before the user's narrowing: a
	// ChatGPT account's model it lacks is listed by magpie's id after it
	// (provider.CodexListedBeside)
	backend := make(map[string]bool, len(own))
	for _, m := range own {
		if o, ok := m.(map[string]any); ok {
			if slug, _ := o["slug"].(string); slug != "" {
				backend[slug] = true
			}
		}
	}
	// a model the user typed in that the list hides, as ChatGPT hides
	// gpt-5.6-sol while it retires it, is shown: Codex offers no hidden
	// one, and by magpie's id beside it it would lose the entry's own
	// instructions, tool search and limits (sleepy_bin_cat on X). All else
	// of the entry stays, the upgrade it names too, which Codex asks about
	// once and moves nobody by itself. Every other hidden one stays hidden.
	// Codex's last list has the entry as it was handed it: hidden again
	// once the user took the model out.
	see := codexVisibility(cached)
	for _, m := range own {
		if o, ok := m.(map[string]any); ok {
			slug, _ := o["slug"].(string)
			if v, _ := o["visibility"].(string); v != see(slug, v) {
				o["visibility"] = see(slug, v)
			}
		}
	}
	// the windows the user set on the codex provider, as /v1/models says
	// them (#674); a cached entry, which keeps what magpie handed Codex
	// last, takes the account's own list's back when none is set
	window := provider.CodexNativeWindow(cached)
	// and the thresholds the user set there, which Codex compacts at
	// within that window
	compact := provider.CodexNativeCompact()
	for _, m := range own {
		if o, ok := m.(map[string]any); ok {
			slug, _ := o["slug"].(string)
			base, _ := o["context_window"].(float64) // decoded backend or cache JSON
			top, _ := o["max_context_window"].(float64)
			if n, most, ok := window(slug, int(base), int(top)); ok {
				codexcat.Window(o, n, most)
			}
			codexcat.Compacts(o, compact(slug), cached)
		}
	}
	// The backend lists every model the ChatGPT account can reach. When the
	// user picked among them on the codex provider, keep the list to those:
	// their pick governs Codex's own models, not just magpie's added ones.
	// A hidden one stays: it is never in a picker, magpie's included
	// (parseCodexModels), and Codex uses it for jobs of its own. One of them
	// is codex-auto-review. Without it in the list, Codex's auto-review runs
	// on the conversation's own model at low effort
	// (codex-rs/ext/guardian-reviewer select_review_model), and so it is
	// charged where that model is (#1460).
	if keep, narrowed := provider.CodexNativePicked(); narrowed {
		kept := own[:0]
		for _, m := range own {
			o, _ := m.(map[string]any)
			if v, _ := o["visibility"].(string); v == "hide" {
				kept = append(kept, m)
				continue
			}
			if slug, _ := o["slug"].(string); slug != "" && !keep[slug] {
				continue
			}
			kept = append(kept, m)
		}
		own = kept
	}
	// and the ones taken out of Codex's list on the Agents page
	if off := provider.CodexNativeHidden(); len(off) > 0 {
		kept := own[:0]
		for _, m := range own {
			o, _ := m.(map[string]any)
			if slug, _ := o["slug"].(string); off[slug] {
				continue
			}
			kept = append(kept, m)
		}
		own = kept
	}
	// and all of them with Show Codex's own models off: the picker offers
	// magpie's alone. The model Codex is set to and the ones magpie serves
	// stay; a hidden job (codex-auto-review) stays as it does above
	// (iiiiiimone on X: the switch left Codex's picker as it was)
	if out := provider.CodexOwnLeftOut(clients.codexModelNow()); out != nil {
		kept := own[:0]
		for _, m := range own {
			o, _ := m.(map[string]any)
			slug, _ := o["slug"].(string)
			if v, _ := o["visibility"].(string); v != "hide" && slug != "" && out(slug) {
				continue
			}
			kept = append(kept, m)
		}
		own = kept
	}
	// a Codex here for account failover alone, not connected to magpie,
	// keeps to its own models (#1385: 62 of magpie's were in its list)
	var ms []catalog.Model
	if !clients.codexOwnOnly() {
		ms = provider.CodexListedBeside(backend)
	}
	// Codex's own, as the user left them in its list, and a ChatGPT
	// account's that the sign-in's list lacks
	mine := make(map[string]bool, len(own))
	for _, m := range own {
		if o, ok := m.(map[string]any); ok {
			if slug, _ := o["slug"].(string); slug != "" {
				mine[slug] = true
			}
		}
	}
	for _, m := range ms {
		if codexcat.ChatGPTOwn(m.ID) {
			mine[m.ID] = true
		}
	}
	reader := codexcat.Reader{Effort: codexcat.NewSessionEffort(), Audio: audio}
	all := append(own, reader.Entries(ms, len(own)+100)...)
	codexcat.Order{
		Positions: provider.CodexOrder(),
		Used:      usage.CodexUsed(),
		Own:       func(slug string) bool { return mine[slug] },
	}.Fit(all)
	return all
}

// codexVisibility is the visibility magpie hands Codex a model of its own
// with, given the one its entry has: a hidden one the user typed in is
// listed (provider.CodexTyped). cached is for an entry read from Codex's
// last list, which has it as magpie handed it: listed there, hidden by the
// backend and not typed now, it is hidden again.
func codexVisibility(cached bool) func(slug, was string) string {
	typed := provider.CodexTyped()
	var hides []string
	if cached {
		hides = provider.CodexHides()
	}
	return func(slug, was string) string {
		switch {
		case was == "hide" && typed[slug]:
			return "list"
		case was == "list" && !typed[slug] && slices.Contains(hides, slug):
			return "hide"
		}
		return was
	}
}

// modelsEtag is the X-Models-Etag of a backend reply as Codex should read
// it: with magpie's models in it, as the list's own ETag has them, so a
// change to either has Codex ask for the list again.
func (clients *Agents) modelsEtag(ctx context.Context, h http.Header) {
	if v := h.Get("X-Models-Etag"); v != "" {
		h.Set("X-Models-Etag", codexcat.WithTag(v, levelsTag(ctx, clients.codexListTag())))
	}
}

// codexCatalogReply marks a request whose reply's X-Models-Etag is
// magpie's model list's, above a vendor's passed one.
type codexCatalogReply struct{}

// codexCachedListEtag is the backend's tag for r's sign-in and client
// version's last model list, or "" when none is cached. A turn on a
// magpie model has no ChatGPT reply headers to carry it, and this never
// asks the backend for a list (#7129).
func codexCachedListEtag(r *http.Request) string {
	lookup := *r
	if auth, kept := r.Context().Value(codexListAuth{}).(string); kept {
		if auth == "" {
			return ""
		}
		lookup.Header = r.Header.Clone()
		lookup.Header.Set("Authorization", auth)
	}
	u := *r.URL
	lookup.URL = &u
	q := url.Values{}
	if version := r.Header.Get("Version"); version != "" {
		q.Set("client_version", version)
	}
	u.RawQuery = q.Encode()
	codexLists.Lock()
	defer codexLists.Unlock()
	if e := codexLists.at[codexListKey(&lookup)]; e != nil && e.body != nil {
		return e.etag
	}
	return ""
}

func (clients *Agents) codexModelNow() string {
	if clients.CodexModelNow == nil {
		return ""
	}
	return clients.CodexModelNow()
}

func (clients *Agents) codexOwnOnly() bool {
	return clients.CodexOwnOnly != nil && clients.CodexOwnOnly()
}

// codexListTag is the tag of the list codexModels hands out now.
func (clients *Agents) codexListTag() string {
	if clients.codexOwnOnly() {
		return provider.CodexOwnListTag()
	}
	// with the models Codex used, which codexcat.Order.Fit brings to the top
	tag := provider.CodexListTag()
	if used := usage.CodexUsed(); len(used) > 0 {
		tag += "." + codexcat.UsedTag(used)
	}
	return tag
}

// codexInput restores summaries magpie made. For a magpie model, it also
// replaces Codex's compaction trigger with a request to summarise the input.
// OpenAI's own models keep the trigger for their backend to handle.
func codexInput(body []byte, magpieModel bool) (_ []byte, compact bool) {
	return codexInputAs(body, magpieModel, false)
}

// codexInputAs is codexInput, the trigger kept for a magpie model too
// when native says its provider compacts natively (NativeCompaction,
// #1099): the summaries magpie made before are still restored.
func codexInputAs(body []byte, magpieModel, native bool) (_ []byte, compact bool) {
	if !anyInputItem(body, func(it []byte) bool { return codexInputItemChanges(it, magpieModel, native) }) {
		return body, false
	}
	var q map[string]json.RawMessage
	if decodeJSONView(body, &q) != nil {
		return body, false
	}
	var items []map[string]any
	if json.Unmarshal(q["input"], &items) != nil {
		return body, false
	}
	changed := false
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		switch it["type"] {
		case "compaction", "compaction_summary":
			enc, _ := it["encrypted_content"].(string)
			msg, ours := codexsummary.Message(enc)
			if !ours {
				out = append(out, it) // OpenAI's own, for OpenAI
				continue
			}
			changed = true
			if msg != nil {
				out = append(out, msg)
			}
		case "compaction_trigger":
			if !magpieModel || native {
				out = append(out, it)
				continue
			}
			changed, compact = true, true
			out = append(out, userMessage(codexCompactPrompt))
		case "reasoning":
			// OpenAI accepts no reasoning content parts in replayed input.
			// Drop the item so its encrypted_content cannot fail there too.
			if !magpieModel {
				if content, present := it["content"]; present && content != nil {
					parts, ok := content.([]any)
					if !ok || len(parts) > 0 {
						changed = true
						continue
					}
				}
				// Nor reasoning with nothing sealed in it — another vendor's,
				// only an id (rs_…): OpenAI, which keeps nothing (store is
				// false), looks the id up and answers 404 "Item … not found".
				// Nor Claude's block magpie carried in one (claudeseal),
				// which OpenAI would refuse as invalid_encrypted_content:
				// before magpie carried it, the item had nothing sealed
				if enc, _ := it["encrypted_content"].(string); enc == "" || claudeseal.Is(enc) {
					changed = true
					continue
				}
			}
			out = append(out, it)
		default:
			out = append(out, it)
		}
	}
	if !changed {
		return body, false
	}
	if compact {
		// Responses Lite offers Codex's tools as an additional_tools input
		// item, not in tools (codex/gpt-6-astra's entry is Codex's own):
		// left in, the summary request still offered every one of them,
		// and the model could call one rather than write the summary
		// (likely WuSix's "the model wrote no summary", 3 times in a row,
		// on Discord)
		kept := out[:0]
		for _, it := range out {
			if it["type"] != additionalToolsItem {
				kept = append(kept, it)
			}
		}
		out = kept
	}
	b, _ := json.Marshal(out)
	q["input"] = b
	if compact {
		// the summary is text; a tool call would be no summary, so it
		// offers none. Otherwise it goes as Codex asks for its own summary
		// from a provider it reaches itself: "tools": [] (not left out,
		// #1511), streamed with its tool_choice — a relay in front of the
		// ChatGPT backend turns away one that isn't ("invalid codex
		// request", #292)
		q["tools"] = json.RawMessage("[]")
		q["tool_choice"] = json.RawMessage(`"auto"`)
		q["parallel_tool_calls"] = json.RawMessage("false")
		if cm, ok := localCompactionMeta(q["client_metadata"]); ok {
			q["client_metadata"] = cm
		}
	}
	nb, err := marshalJSON(q)
	if err != nil {
		return body, false
	}
	return nb, compact
}

// codexInputItemChanges reports whether codexInputAs would put another in
// the place of it, an input item, or leave it out: read as the rewrite
// reads it (a map[string]any), without decoding the conversation.
func codexInputItemChanges(it []byte, magpieModel, native bool) bool {
	typ, _ := stringBytes(memberOrNil(it, "type"))
	switch {
	case string(typ) == "compaction" || string(typ) == "compaction_summary":
		enc, _ := stringBytes(memberOrNil(it, "encrypted_content"))
		return hasPrefix(enc, magpieCompaction)
	case string(typ) == "compaction_trigger":
		return magpieModel && !native
	case string(typ) == "reasoning":
		if magpieModel {
			return false
		}
		if c := memberOrNil(it, "content"); c != nil && string(c) != "null" {
			if c[0] != '[' {
				return true
			}
			empty := true
			eachElement(c, func([]byte) bool { empty = false; return false })
			if !empty {
				return true
			}
		}
		enc, _ := stringBytes(memberOrNil(it, "encrypted_content"))
		return len(enc) == 0 || hasPrefix(enc, claudeseal.Mark)
	}
	return false
}

// turnMetadataHeader is where Codex says what a request is for, as it does
// in client_metadata's x-codex-turn-metadata too.
const turnMetadataHeader = provider.CodexTurnMetadata

// withTurnModel is body, a Codex request, with the turn's metadata in its
// client_metadata naming model (provider.CodexTurnModel), every other byte
// as it was.
func withTurnModel(body []byte, model string) []byte {
	meta := topGet(body, "client_metadata").Get("x-codex-turn-metadata")
	if meta.Type != gjson.String || meta.Index <= 0 {
		return body
	}
	to := provider.CodexTurnModel(meta.Str, model)
	if to == meta.Str {
		return body
	}
	raw, err := marshalPlain(to)
	if err != nil {
		return body
	}
	return slices.Concat(body[:meta.Index], raw, body[meta.Index+len(meta.Raw):])
}

// localCompactionTurn is Codex's turn metadata for a compaction magpie
// summarises itself, as Codex says it of the summary it asks a provider
// for: compaction.implementation "responses", not the remote
// "responses_compaction_v2" Codex named when it sent a compaction_trigger
// (Codex 0.162.1 under a provider named "OpenAI" and under another, both
// captured). The trigger is gone from what magpie sends, so the request
// said remote compaction and carried none, a shape Codex itself never
// sends. A relay that only takes Codex's own requests refused magpie's
// compaction with "invalid codex request" (#2352, #1171). Everything
// else stays byte for byte; false when there's nothing to change.
func localCompactionTurn(meta string) (string, bool) {
	if !strings.Contains(meta, `"compaction"`) {
		return meta, false
	}
	var m struct {
		Compaction *struct {
			Implementation *string `json:"implementation"`
		} `json:"compaction"`
	}
	if json.Unmarshal([]byte(meta), &m) != nil || m.Compaction == nil || m.Compaction.Implementation == nil {
		return meta, false
	}
	impl := *m.Compaction.Implementation
	if impl == "responses" {
		return meta, false
	}
	was, _ := json.Marshal(impl)
	old := `"implementation":` + string(was)
	if strings.Count(meta, old) != 1 {
		return meta, false
	}
	return strings.Replace(meta, old, `"implementation":"responses"`, 1), true
}

// localCompactionMeta is a request's client_metadata with its
// x-codex-turn-metadata made localCompactionTurn's.
func localCompactionMeta(raw json.RawMessage) (json.RawMessage, bool) {
	var cm map[string]json.RawMessage
	var meta string
	if json.Unmarshal(raw, &cm) != nil || json.Unmarshal(cm["x-codex-turn-metadata"], &meta) != nil {
		return raw, false
	}
	turn, ok := localCompactionTurn(meta)
	if !ok {
		return raw, false
	}
	cm["x-codex-turn-metadata"], _ = marshalPlain(turn)
	out, err := marshalPlain(cm)
	if err != nil {
		return raw, false
	}
	return out, true
}

// withoutBareReasoning is a Responses request without the reasoning items
// that have nothing sealed in them, where store isn't true: an id and a
// summary only, as magpie gives Codex in a translated reply (rs_ and
// newID). OpenAI's API and Azure OpenAI's look such an item up among the
// items they stored, and with store false they stored none, so the whole
// request goes back 400 "Item with id 'rs_…' not found" (#1008); its
// summary was the model's notes to itself, which no model reads back.
func withoutBareReasoning(body []byte) []byte {
	if !bodyHas(body, `"reasoning"`) || !anyInputItem(body, func(it []byte) bool {
		r := reasoningOf(it)
		return r.typeOK && r.encOK && r.reasoning && !r.sealed
	}) {
		return body
	}
	var q map[string]json.RawMessage
	if decodeJSONView(body, &q) != nil {
		return body
	}
	var store bool
	if decodePart(q["store"], &store, shareRaw) == nil && store {
		return body
	}
	var items []json.RawMessage
	if decodePart(q["input"], &items, shareRaw) != nil {
		return body
	}
	kept := items[:0:0]
	for _, it := range items {
		var t struct {
			Type string `json:"type"`
			Enc  string `json:"encrypted_content"`
		}
		if decodePart(it, &t, shareRaw) == nil && t.Type == "reasoning" && t.Enc == "" {
			continue
		}
		kept = append(kept, it)
	}
	if len(kept) == len(items) {
		return body
	}
	q["input"], _ = marshalJSON(kept)
	b, err := marshalJSON(q)
	if err != nil {
		return body
	}
	return b
}

// reasoningLook is what decoding an input item into the structs the
// reasoning rewrites read it by gives: its type is reasoning, something
// is sealed in it, it has its text; and whether a decode of its type
// beside each other field succeeds.
type reasoningLook struct {
	reasoning, sealed, text  bool
	typeOK, encOK, contentOK bool
}

// reasoningOf is reasoningLook of it, an input item. Its keys are matched
// as encoding/json matches a field's name (bytes.EqualFold), the last one
// standing. A plain item is read where it lies, nothing decoded; one with
// a key escaped or past ASCII, a type that is, or a null where a field
// is, is decoded.
func reasoningOf(it []byte) reasoningLook {
	if len(it) == 0 {
		return reasoningLook{}
	}
	switch it[0] {
	case 'n':
		return reasoningLook{typeOK: true, encOK: true, contentOK: true}
	case '{':
	default:
		return reasoningLook{}
	}
	r := reasoningLook{typeOK: true, encOK: true, contentOK: true}
	slow := false
	eachMember(it, func(k, v []byte) bool {
		name := k[1 : len(k)-1]
		if !plainASCII(name) {
			slow = true
			return false
		}
		field := bytes.EqualFold(name, []byte("type")) || bytes.EqualFold(name, []byte("encrypted_content")) || bytes.EqualFold(name, []byte("content"))
		if field && v[0] == 'n' {
			slow = true
			return false
		}
		switch {
		case bytes.EqualFold(name, []byte("type")):
			if v[0] != '"' {
				r.typeOK = false
				return true
			}
			typ := v[1 : len(v)-1]
			if !plainASCII(typ) {
				slow = true
				return false
			}
			r.reasoning = string(typ) == "reasoning"
		case bytes.EqualFold(name, []byte("encrypted_content")):
			r.encOK = r.encOK && v[0] == '"'
			r.sealed = len(v) > 2
		case bytes.EqualFold(name, []byte("content")):
			r.contentOK = r.contentOK && v[0] == '['
			r.text = false
			eachElement(v, func([]byte) bool { r.text = true; return false })
		}
		return true
	})
	if !slow {
		return r
	}
	var te struct {
		Type string `json:"type"`
		Enc  string `json:"encrypted_content"`
	}
	var tc struct {
		Type    string            `json:"type"`
		Content []json.RawMessage `json:"content"`
	}
	errE, errC := decodeJSON(it, &te), decodeJSON(it, &tc)
	var tt struct {
		Type string `json:"type"`
	}
	errT := decodeJSON(it, &tt)
	return reasoningLook{reasoning: tt.Type == "reasoning", sealed: te.Enc != "", text: len(tc.Content) > 0,
		typeOK: errT == nil, encOK: errE == nil, contentOK: errC == nil}
}

// withoutReasoningText is a Responses request without the reasoning items
// that carry their text (content parts), as another vendor's model wrote
// them: DeepSeek's, which a routing group handed Codex with its own
// encrypted_content beside the text. OpenAI's API, the ChatGPT backend and
// a relay in front of them take a reasoning item's content only empty, and
// turn the whole request away over one (#1411); its seal is no more theirs
// than its text, so the item goes, as codexInput leaves it out for one of
// Codex's own models.
func withoutReasoningText(body []byte) []byte {
	if !bodyHas(body, `"reasoning"`) || !anyInputItem(body, func(it []byte) bool {
		r := reasoningOf(it)
		return r.typeOK && r.contentOK && r.reasoning && r.text
	}) {
		return body
	}
	var q map[string]json.RawMessage
	if decodeJSONView(body, &q) != nil {
		return body
	}
	var items []json.RawMessage
	if decodePart(q["input"], &items, shareRaw) != nil {
		return body
	}
	kept := items[:0:0]
	for _, it := range items {
		var t struct {
			Type    string            `json:"type"`
			Content []json.RawMessage `json:"content"`
		}
		if decodePart(it, &t, shareRaw) == nil && t.Type == "reasoning" && len(t.Content) > 0 {
			continue
		}
		kept = append(kept, it)
	}
	if len(kept) == len(items) {
		return body
	}
	q["input"], _ = marshalJSON(kept)
	b, err := marshalJSON(q)
	if err != nil {
		return body
	}
	return b
}

// withoutOffsetlessCitations is a Responses request without the
// output_text annotations that lack the offsets OpenAI's schema wants on
// every one, as another vendor's Responses reply wrote them (Volcengine
// Ark's url_citation, #4921): Codex stored the reply magpie relayed, and
// where that schema holds — the ChatGPT backend, OpenAI's API, a relay in
// front of them — the replay was refused whole, every turn of the thread
// with it. Such an annotation goes; the text, and a citation with its
// offsets, stay as they came.
func withoutOffsetlessCitations(body []byte) []byte {
	if !bodyHas(body, `"annotations"`) || !anyInputItem(body, itemCitesWithoutOffsets) {
		return body
	}
	q, err := rawObject(body)
	if err != nil {
		return body
	}
	items, err := rawArray(q["input"])
	if err != nil {
		return body
	}
	changed := false
	for i, raw := range items {
		if !itemCitesWithoutOffsets(raw) {
			continue
		}
		it, err := rawObject(raw)
		if err != nil {
			continue
		}
		parts, err := rawArray(it["content"])
		if err != nil {
			continue
		}
		itemChanged := false
		for j, p := range parts {
			part, err := rawObject(p)
			if err != nil || string(part["type"]) != `"output_text"` {
				continue
			}
			notes := elementsOf(part["annotations"])
			if notes == nil {
				continue
			}
			kept := notes[:0]
			dropped := false
			for _, a := range notes {
				if annotationLacksOffsets(a) {
					dropped = true
					continue
				}
				kept = append(kept, a)
			}
			if dropped {
				part["annotations"], _ = marshalPlain(kept)
				parts[j], _ = marshalPlain(part)
				itemChanged = true
			}
		}
		if itemChanged {
			it["content"], _ = marshalPlain(parts)
			items[i], _ = marshalPlain(it)
			changed = true
		}
	}
	if !changed {
		return body
	}
	q["input"], _ = marshalPlain(items)
	nb, err := marshalPlain(q)
	if err != nil {
		return body
	}
	return nb
}

// itemCitesWithoutOffsets is whether it, an input item, carries an
// output_text annotation without the offsets OpenAI's schema wants, read
// as the scan reads it, without decoding the conversation.
func itemCitesWithoutOffsets(it []byte) bool {
	if !bodyHas(it, `"annotations"`) {
		return false
	}
	for _, part := range elementsOf(memberOrNil(it, "content")) {
		if typ, _ := stringBytes(memberOrNil(part, "type")); string(typ) != "output_text" {
			continue
		}
		for _, a := range elementsOf(memberOrNil(part, "annotations")) {
			if annotationLacksOffsets(a) {
				return true
			}
		}
	}
	return false
}

// openaiItemPrefix is the id prefix OpenAI takes for each kind of call item
// a vendor's reply may have handed Codex with another: magpie, or the
// vendor, gave a tool search's and a custom tool's call a function_call's
// id (fc_…), and Codex hands the item back on every later turn. OpenAI's
// own models and the ChatGPT backend turn the whole request away ("Invalid
// 'input[98].id': 'fc_…'. Expected an ID that begins with 'tsc'", "…with
// 'ctc'"), Codex's compaction with it.
var openaiItemPrefix = map[string]string{
	"tool_search_call": "tsc_",
	"custom_tool_call": "ctc_",
}

// callItemIDs is a Responses request whose call items have ids OpenAI
// takes (openaiItemPrefix): fc_X goes as tsc_X or ctc_X, the call_id the
// call's output names it by as it was, and the rest of the request byte
// for byte.
func callItemIDs(body []byte) []byte {
	if !bodyHas(body, `"tool_search_call"`) && !bodyHas(body, `"custom_tool_call"`) {
		return body
	}
	if !anyInputItem(body, func(it []byte) bool {
		typ, _ := stringBytes(memberOrNil(it, "type"))
		prefix := openaiItemPrefix[string(typ)]
		id, _ := stringBytes(memberOrNil(it, "id"))
		return prefix != "" && len(id) > 0 && !hasPrefix(id, prefix)
	}) {
		return body
	}
	var q map[string]json.RawMessage
	if decodeJSONView(body, &q) != nil {
		return body
	}
	var items []json.RawMessage
	if decodePart(q["input"], &items, shareRaw) != nil {
		return body
	}
	changed := false
	for i, raw := range items {
		var it map[string]json.RawMessage
		var typ, id string
		if decodePart(raw, &it, shareRaw) != nil || decodePart(it["type"], &typ, shareRaw) != nil {
			continue
		}
		prefix := openaiItemPrefix[typ]
		if prefix == "" || decodePart(it["id"], &id, shareRaw) != nil || id == "" || strings.HasPrefix(id, prefix) {
			continue
		}
		if _, rest, ok := strings.Cut(id, "_"); ok && rest != "" {
			id = prefix + rest
		} else {
			id = prefix + id
		}
		it["id"], _ = json.Marshal(id)
		if b, err := marshalPlain(it); err == nil {
			items[i], changed = b, true
		}
	}
	if !changed {
		return body
	}
	q["input"], _ = marshalPlain(items)
	nb, err := marshalPlain(q)
	if err != nil {
		return body
	}
	return nb
}

// validatesItemIDs reports whether p checks a Responses input item's id
// as OpenAI does, without having to be told by a refusal: OpenAI's API,
// Azure OpenAI's, the ChatGPT backend behind a Codex sign-in, and Copilot's
// /responses in front of them.
func validatesItemIDs(p provider.Provider) bool {
	return strings.HasSuffix(p.VendorHost(), "openai.com") || p.IsAzure() ||
		p.Account != nil && (p.Account.Agent == "codex" || p.Account.Agent == "copilot")
}

// itemIDCap is the most characters an input item's id may have: OpenAI's
// API, the ChatGPT backend, and Copilot's /responses in front of them turn
// a longer one away — "Invalid 'input[1].id': string too long. Expected a
// string with maximum length 64, but got a string with length 420
// instead" (isnine, #4525; ghjkllasdf-fake's 444 alike, #4527: Copilot
// gives its items ids hundreds of characters long, and Codex carries each
// one back on every later turn). A call's call_id is another field's to
// bound, as BoundCallID does.
const itemIDCap = 64

// boundItemID is id, of at most itemIDCap characters, as an upstream that
// checks item ids takes it: one longer goes as its kind's prefix and the
// sha256 of the whole of it, cut to fit. The kind comes from typ
// (itemKindPrefix, openaiItemPrefix's for a call), and only an item of another
// kind takes a prefix from its id: Copilot's own ids can be opaque, + and
// / in them and no prefix at the front, and a bare digest passed the
// length and the characters and still had the whole request turned away
// with an empty "invalid_request_body" (#5266). The same id goes to the
// same shorter one every turn, and no two ids land on one (a plain cut
// could: ids of a vendor can begin alike).
func boundItemID(id, typ string) string {
	sum := sha256.Sum256([]byte(id))
	digest := hex.EncodeToString(sum[:])
	prefix := openaiItemPrefix[typ]
	if prefix == "" {
		prefix = itemKindPrefix[typ]
	}
	if prefix == "" {
		if i := strings.IndexByte(id, '_'); i > 0 && i <= 4 && safeID([]byte(id[:i])) {
			prefix = id[:i+1]
		}
	}
	return prefix + digest[:itemIDCap-len(prefix)]
}

// idOptional are the kinds of input item whose id OpenAI's /responses
// takes left out ("" is a message given with no type), as OpenAI's own SDK
// has them (openai-go v3.42.0's ResponseInputItemUnionParam: the id is
// param.Opt on each of these, required on the rest). One of these with an
// id too long goes without it, which every upstream that checks ids takes:
// Copilot answered a message's and a call's overlong id left out with 200,
// and the same id as a bare digest with an empty 400 "invalid_request_body"
// (isnine on #4525, echo_ts after Codex's compaction). A call and its
// output keep their call_id, which pairs them.
var idOptional = map[string]bool{
	"": true, "message": true,
	"function_call": true, "function_call_output": true,
	"custom_tool_call": true, "custom_tool_call_output": true,
	"tool_search_call": true, "tool_search_output": true,
	"computer_call_output": true,
	"shell_call":           true, "shell_call_output": true,
	"apply_patch_call": true, "apply_patch_call_output": true,
	"mcp_approval_response": true,
	"additional_tools":      true,
	"compaction":            true,
}

// itemKindPrefix is the prefix OpenAI gives the id of each kind of input
// item that can't go without one (openai-go's id "required"), which
// boundItemID binds an overlong id under. Copilot hands these out opaque
// too: a web_search_call's id ~450 characters of Base64 with no ws_ at the
// front, which as a bare digest had the whole request turned away with the
// same empty 400 "invalid_request_body" (echo_ts, native web search on
// Copilot). A kind not here (local_shell_call, item_reference, program)
// keeps the prefix its own id has.
var itemKindPrefix = map[string]string{
	"reasoning":             "rs_",
	"web_search_call":       "ws_",
	"file_search_call":      "fs_",
	"computer_call":         "cu_",
	"image_generation_call": "ig_",
	"code_interpreter_call": "ci_",
	"mcp_call":              "mcp_",
	"mcp_list_tools":        "mcpl_",
	"mcp_approval_request":  "mcpr_",
}

// plainItemIDs is a Responses request whose input items' ids are of
// [A-Za-z0-9_-] only and of itemIDCap characters at most, as OpenAI takes
// them, and the rest of the request byte for byte. Another vendor's reply
// can hand the agent an item whose id has more in it — Muse Spark on
// OpenCode's reasoning id is two joined with a colon ("rs_6aca…:rs_01a1…")
// — and the agent sends it back on every later turn, after a switch too,
// where OpenAI and Copilot turn the whole request away over it (echo_ts).
// Such reasoning goes: an upstream that checks ids never made it, so its
// encrypted_content is another vendor's, which it couldn't read either.
// Reasoning of the characters they take, but longer than they take
// (Copilot's own, #4525), keeps its place, its id bound; any other item (a
// message, a call) keeps what it says, its id left out when it was long and
// may be (idOptional), bound when it was long and may not (boundItemID), or
// with each other character as "_"; a call's call_id, which its output
// names it by, stays as it was.
func plainItemIDs(body []byte) []byte {
	if !bodyHas(body, `"id"`) {
		return body
	}
	if !anyInputItem(body, func(it []byte) bool {
		id, _ := stringBytes(memberOrNil(it, "id"))
		return len(id) > itemIDCap || len(id) > 0 && !safeID(id)
	}) {
		return body
	}
	var q map[string]json.RawMessage
	if decodeJSONView(body, &q) != nil {
		return body
	}
	var items []json.RawMessage
	if decodePart(q["input"], &items, shareRaw) != nil {
		return body
	}
	changed := false
	kept := items[:0:0]
	for _, raw := range items {
		var it map[string]json.RawMessage
		var typ, id string
		if decodePart(raw, &it, shareRaw) != nil || decodePart(it["id"], &id, shareRaw) != nil || id == "" ||
			len(id) <= itemIDCap && safeIDChars.MatchString(id) {
			kept = append(kept, raw)
			continue
		}
		changed = true
		// another vendor's reasoning goes; the vendor's own, only too
		// long, stays with its seal
		if decodePart(it["type"], &typ, shareRaw) == nil && typ == "reasoning" && !safeIDChars.MatchString(id) {
			continue
		}
		switch {
		case len(id) > itemIDCap && idOptional[typ]:
			delete(it, "id")
		case len(id) > itemIDCap:
			it["id"], _ = json.Marshal(boundItemID(id, typ))
		default:
			it["id"], _ = json.Marshal(unsafeToolID.ReplaceAllString(id, "_"))
		}
		b, err := marshalPlain(it)
		if err != nil {
			return body
		}
		kept = append(kept, b)
	}
	if !changed {
		return body
	}
	q["input"], _ = marshalPlain(kept)
	nb, err := marshalPlain(q)
	if err != nil {
		return body
	}
	return nb
}

// longCallID finds a call_id longer than the ChatGPT backend takes.
var longCallID = lazyre.New(`"call_id"\s*:\s*"[^"]{65,}"`)

// boundCallIDs is a Responses request with every call_id longer than 64
// characters as provider.BoundCallID has it, the rest of the request byte
// for byte (#732, congee949): a conversation that had a foreign provider's
// tool calls (two ids joined, 86 or 87 characters) went on Codex's own
// ChatGPT sign-in as it came, and the backend turned it away with 400
// "input[7].call_id … maximum length 64". A call and its output get the
// same id, on every request.
func boundCallIDs(body []byte) []byte {
	if !longCallID.Match(body) {
		return body
	}
	var q map[string]json.RawMessage
	if decodeJSONView(body, &q) != nil {
		return body
	}
	var items []json.RawMessage
	if decodePart(q["input"], &items, shareRaw) != nil {
		return body
	}
	changed := false
	for i, raw := range items {
		var it map[string]json.RawMessage
		var id string
		if decodePart(raw, &it, shareRaw) != nil || decodePart(it["call_id"], &id, shareRaw) != nil {
			continue
		}
		b := provider.BoundCallID(id)
		if b == id {
			continue
		}
		it["call_id"], _ = json.Marshal(b)
		if nb, err := marshalPlain(it); err == nil {
			items[i], changed = nb, true
		}
	}
	if !changed {
		return body
	}
	q["input"], _ = marshalPlain(items)
	nb, err := marshalPlain(q)
	if err != nil {
		return body
	}
	return nb
}

// openaiOnly are the parts of a Responses request Codex sends only to a
// provider named "OpenAI": its built-in one (signed in, through
// openai_base_url), or CC Switch's table so named for remote compaction.
// Under any other name Codex leaves them out itself (client.rs, !is_openai):
// output token replay's include and the sealed output it carries back on a
// message or call (encrypted_content on any item but reasoning and a
// compaction).
var openaiOnly = [][]byte{[]byte(`"internal_chat_message_metadata_passthrough"`),
	[]byte(`"encrypted_function_args"`), []byte(`"stream_options"`), []byte(`"configuration_update"`), []byte(`"other"`),
	[]byte(`"` + outputReplay + `"`), []byte(`"encrypted_content"`)}

// outputReplay is what Codex asks OpenAI for with output token replay on
// (client.rs): each message's and call's own sealed copy. Copilot's
// /responses refuses it ("Invalid value: 'output.encrypted_content'",
// echo_ts), as an API that isn't OpenAI's may.
const outputReplay = "output.encrypted_content"

// keepsSeal are the input items whose encrypted_content Codex sends any
// provider (ResponseItem::clear_encrypted_content leaves only these): a
// reasoning item's, which foreignReasoning takes out once refused, and a
// compaction's.
var keepsSeal = map[string]bool{`"reasoning"`: true, `"compaction"`: true, `"compaction_summary"`: true, `"context_compaction"`: true}

// forVendor is a Responses request as Codex sends it to a provider not
// OpenAI's: without its messages' internal metadata, a call's
// encrypted_function_args, stream_options' reasoning_summary_delivery,
// configuration_update items (the last one's effort at the top instead),
// unknown historical items Codex writes as other,
// output.encrypted_content in its include,
// and the sealed output (encrypted_content) on a message or call that an
// OpenAI model wrote earlier in the conversation; and, for a summary ask
// of magpie's own (compaction, codexCompact), with its developer messages
// as the system ones they are (developerAsSystem) — Codex's own turns
// keep the role, which a relay may be checking them by (#350, #1758).
// A relay that checks it is Codex's turned the lot away ("invalid codex
// request", #292), and Copilot the include (echo_ts). OpenAI's API, the
// ChatGPT backend and another magpie (for non-compaction turns: the remote
// magpie runs forVendor against its own upstream, #10256) get it as it came;
// so does anything else, byte for byte, when none of them is in it.
func forVendor(p provider.Provider, body []byte, compaction bool) []byte {
	if p.Account != nil && p.Account.Agent == "codex" || strings.HasSuffix(p.VendorHost(), "openai.com") || !compaction && p.IsRemoteMagpie() {
		return body
	}
	if compaction {
		body = developerAsSystem(body, "input")
	}
	if !slices.ContainsFunc(openaiOnly, func(k []byte) bool { return bodyHasBytes(body, k) }) || !forVendorChanges(body) {
		return body
	}
	q, err := rawObject(body)
	if err != nil {
		return body
	}
	changed := false
	// Codex's stream_options holds reasoning_summary_delivery alone; another
	// client's other options stay
	if so, err := rawObject(q["stream_options"]); err == nil {
		if _, ok := so["reasoning_summary_delivery"]; ok {
			changed = true
			delete(so, "reasoning_summary_delivery")
			if q["stream_options"], _ = marshalPlain(so); len(so) == 0 {
				delete(q, "stream_options")
			}
		}
	}
	var include []string
	if decodeJSON(q["include"], &include) == nil && slices.Contains(include, outputReplay) {
		changed = true
		if include = slices.DeleteFunc(include, func(v string) bool { return v == outputReplay }); len(include) == 0 {
			delete(q, "include")
		} else {
			q["include"], _ = marshalPlain(include)
		}
	}
	if items, err := rawArray(q["input"]); err == nil {
		updated := "" // the effort the agent changed to mid-thread
		out := items[:0]
		for _, raw := range items {
			it, err := rawObject(raw)
			if err != nil {
				out = append(out, raw)
				continue
			}
			if jsonStringIs(it["type"], "configuration_update") {
				changed = true
				if e := configEffort(it["reasoning"]); e != "" {
					updated = e
				}
				continue
			}
			if string(it["type"]) == `"other"` {
				changed = true
				continue
			}
			_, meta := it["internal_chat_message_metadata_passthrough"]
			_, sealed := it["encrypted_function_args"]
			_, replay := it["encrypted_content"]
			replay = replay && !keepsSeal[string(it["type"])]
			if meta || sealed || replay {
				changed = true
				delete(it, "internal_chat_message_metadata_passthrough")
				delete(it, "encrypted_function_args")
				if replay {
					delete(it, "encrypted_content")
				}
				raw, _ = marshalPlain(it)
			}
			out = append(out, raw)
		}
		if changed {
			q["input"], _ = marshalPlain(out)
		}
		// the items go, the change they made stays: at the top, which is
		// all this vendor reads
		if reasoning, err := rawObject(q["reasoning"]); updated != "" && err == nil && reasoning != nil {
			reasoning["effort"], _ = json.Marshal(updated)
			q["reasoning"], _ = marshalPlain(reasoning)
		}
	}
	if !changed {
		return body
	}
	nb, err := marshalPlain(q)
	if err != nil {
		return body
	}
	return nb
}

// keepsAccessPrograms says a Responses request to p goes with its top-level
// access_programs, the Cyber program a request asks the model under
// (OpenAI's Daybreak, magpie-releases#18): to the ChatGPT backend, to
// OpenAI's API, to another magpie (whose own upstream decides), and to a
// relay that takes Codex's requests as Codex sent them (CodexAsSent). Codex
// itself sends the field to nobody else: only with a ChatGPT sign-in, or an
// API key on its provider named "openai" (codex-rs cyber_access_program.rs,
// for_auth and for_provider), which is how it comes to magpie. OpenCode Go
// answers it, for DeepSeek and GLM, with a 503 "Endpoint is unavailable"
// that says nothing of the field (#3172), and no other vendor has a program
// to read in it.
func keepsAccessPrograms(p provider.Provider, in http.Header) bool {
	return p.Account != nil && p.Account.Agent == "codex" ||
		strings.HasSuffix(p.VendorHost(), "openai.com") ||
		p.IsRemoteMagpie() ||
		codexAsSent(p, in)
}

// withoutAccessPrograms is body without its top-level access_programs, the
// rest byte for byte (withoutTopMember).
func withoutAccessPrograms(body []byte) []byte {
	if !bodyHas(body, `"access_programs"`) {
		return body
	}
	return withoutTopMember(body, "access_programs")
}

// forVendorChanges reports whether forVendor has anything to leave out of
// body, read as it reads it, without decoding the conversation: Codex
// sends what the rewrite looks for by name in every request, and its
// metadata on every message, so a word in the body said little.
func forVendorChanges(body []byte) bool {
	so, found, ok := topMember(body, "stream_options")
	if !ok {
		return false
	}
	if found && len(so) > 0 && so[0] == '{' {
		if _, has := memberOf(so, "reasoning_summary_delivery"); has {
			return true
		}
	}
	if inc, found, ok := topMember(body, "include"); !ok {
		return false
	} else if found && bodyHas(inc, `"`+outputReplay+`"`) {
		return true
	}
	return anyInputItem(body, func(it []byte) bool {
		if len(it) == 0 || it[0] != '{' {
			return false
		}
		typ := string(memberOrNil(it, "type"))
		if typ == `"configuration_update"` || typ == `"other"` {
			return true
		}
		_, meta := memberOf(it, "internal_chat_message_metadata_passthrough")
		_, sealed := memberOf(it, "encrypted_function_args")
		_, replay := memberOf(it, "encrypted_content")
		return meta || sealed || replay && !keepsSeal[typ]
	})
}

func userMessage(text string) map[string]any { return codexsummary.UserMessage(text) }

// Codex stops waiting after 300 seconds of silence (stream_idle_timeout_ms).
var compactWithin = 4 * time.Minute

// codexCompact compacts a conversation held by a magpie model: the model
// summarises it, and the summary goes back to Codex as the compaction item
// the backend would have made, marked as magpie's so magpie reads it back
// in later requests.
func (s *Server) codexCompact(w http.ResponseWriter, r *http.Request, body []byte) {
	if turn, ok := localCompactionTurn(r.Header.Get(turnMetadataHeader)); ok {
		r = r.Clone(r.Context())
		r.Header.Set(turnMetadataHeader, turn)
	}
	client := r.Context()
	budget, stop := context.WithTimeoutCause(client, compactWithin, sideTimedOut{"compaction summary", compactWithin})
	defer stop()
	rec := &recorder{header: http.Header{}, status: 200}
	s.serve(rec, askCompaction(askWhole(r.WithContext(budget))), provider.Responses, body)
	if client.Err() != nil {
		return
	}
	if timeout, ok := sideTimeout(budget); ok {
		writeError(w, provider.Responses, http.StatusGatewayTimeout, "compaction: "+timeout.Error())
		return
	}
	if rec.status >= 400 {
		copyErrorHeaders(w.Header(), rec.header)
		if ct := rec.header.Get("Content-Type"); ct != "" {
			w.Header().Set("Content-Type", ct)
		}
		w.WriteHeader(rec.status)
		w.Write(rec.body.Bytes())
		return
	}
	res, err := compactReply(rec.body.Bytes())
	if t := bytes.TrimSpace(rec.body.Bytes()); err == nil && res.Status == "" && (len(t) == 0 || t[0] != '{') {
		err = errEndedShort
	}
	if err == nil && res.Status == "incomplete" {
		// cut short — its output limit — it's no summary (#2274)
		why := "unknown"
		var d struct {
			Reason string `json:"reason"`
		}
		if json.Unmarshal(res.IncompleteDetails, &d) == nil && d.Reason != "" {
			why = d.Reason
		}
		err = fmt.Errorf("%s (%s)", incompleteReply, why)
	}
	if err != nil {
		writeError(w, provider.Responses, http.StatusBadGateway, "compaction: "+err.Error())
		return
	}
	sum := res.summary()
	if strings.TrimSpace(sum) == "" {
		writeError(w, provider.Responses, http.StatusBadGateway, "compaction: the model wrote no summary"+answeredWith(res.Output))
		return
	}
	id := res.ID
	if id == "" {
		id = fmt.Sprintf("resp_magpie_%d", time.Now().UnixNano())
	}
	item := map[string]any{"type": "compaction", "id": "cmp_" + strings.TrimPrefix(id, "resp_"),
		"encrypted_content": codexsummary.Encrypted(sum)}
	done := map[string]any{"id": id, "object": "response", "status": "completed", "output": []any{item}}
	if len(res.Usage) > 0 {
		done["usage"] = res.Usage
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	w.WriteHeader(200)
	for _, ev := range []map[string]any{
		{"type": "response.created", "response": map[string]any{"id": id, "object": "response", "status": "in_progress", "output": []any{}}},
		{"type": "response.output_item.added", "output_index": 0, "item": item},
		{"type": "response.output_item.done", "output_index": 0, "item": item},
		{"type": "response.completed", "response": done},
	} {
		b, _ := json.Marshal(ev)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev["type"], b)
	}
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
}

// itemText is what an input item says, as text: a message's text parts, a
// call's name and arguments, a call's output (its middle left out when
// long), reasoning's summary.
func itemText(it map[string]any) (role, text string) {
	str := func(v any) string { s, _ := v.(string); return s }
	parts := func(v any) string {
		if s, ok := v.(string); ok {
			return s
		}
		var ts []string
		ps, _ := v.([]any)
		for _, p := range ps {
			if m, ok := p.(map[string]any); ok && str(m["text"]) != "" {
				ts = append(ts, str(m["text"]))
			}
		}
		return strings.Join(ts, "\n")
	}
	switch str(it["type"]) {
	case "message", "":
		return cmp.Or(str(it["role"]), "user"), parts(it["content"])
	case "agent_message":
		// a Codex subagent's task, or a message between agents: the
		// user's turn for the agent that receives it, as a translated
		// request reads it (#5259)
		return "user", parts(it["content"])
	case "function_call", "custom_tool_call":
		return "tool call", str(it["name"]) + " " + cmp.Or(str(it["arguments"]), str(it["input"]))
	case "function_call_output", "custom_tool_call_output":
		out := parts(it["output"])
		if len(out) > 4000 {
			out = clipMiddle(out)
		}
		return "tool output", out
	case "reasoning":
		return "reasoning", parts(it["summary"])
	}
	return "", ""
}

// plainCompactMax bounds the conversation's text a plain summary request
// carries; the oldest of it is left out.
const plainCompactMax = 400_000

type compactOutput struct {
	Type      string `json:"type"`
	Name      string `json:"name"`      // a call's tool
	CallID    string `json:"call_id"`   // a function_call's, the id its answer names (#4942)
	Arguments string `json:"arguments"` // a function_call's, as the model wrote them
	Content   []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
}

type compactResult struct {
	ID     string          `json:"id"`
	Output []compactOutput `json:"output"`
	Usage  json.RawMessage `json:"usage"`
	// Status is how the response ended ("completed", "incomplete"), and
	// IncompleteDetails why when it was cut short: max_output_tokens (#1466)
	Status            string          `json:"status"`
	IncompleteDetails json.RawMessage `json:"incomplete_details"`
	Error             *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// summary is the text of a summary reply's messages.
func (res compactResult) summary() string {
	var b strings.Builder
	for _, o := range res.Output {
		if o.Type != "message" {
			continue
		}
		for _, c := range o.Content {
			b.WriteString(c.Text)
		}
	}
	return b.String()
}

// answeredWith says what a summary reply without a summary held instead
// — " (it answered with function_call shell)", " (it answered with
// reasoning)", " (it answered with nothing)" — so the failure says whether
// the model called a tool, only thought, or said nothing.
func answeredWith(out []compactOutput) string {
	if len(out) == 0 {
		return " (it answered with nothing)"
	}
	var kinds []string
	for _, o := range out {
		k := cmp.Or(o.Type, "an untyped item")
		if o.Name != "" {
			k += " " + o.Name
		}
		if !slices.Contains(kinds, k) {
			kinds = append(kinds, k)
		}
	}
	return " (it answered with " + strings.Join(kinds, ", ") + ")"
}

// compactReply reads the summary's reply, a Responses stream as Codex asks
// for it or a response as a whole: the items from output_item.done (the
// ChatGPT backend's completed response lists none), usage from completed.
func compactReply(b []byte) (compactResult, error) {
	var res compactResult
	t := bytes.TrimSpace(b)
	if len(t) > 0 && t[0] == '{' {
		err := json.Unmarshal(t, &res)
		return res, err
	}
	var items []compactOutput
	var failed string
	readSSE(bytes.NewReader(b), func(_, data string) error {
		var ev struct {
			Type     string         `json:"type"`
			Item     compactOutput  `json:"item"`
			Response *compactResult `json:"response"`
			Message  string         `json:"message"` // an error event's
			Error    *struct {
				Message string `json:"message"`
			} `json:"error"` // or nested in its error, as the ChatGPT backend's (#1270)
		}
		if json.Unmarshal([]byte(data), &ev) != nil {
			return nil
		}
		if ev.Response != nil && ev.Response.ID != "" {
			res.ID = ev.Response.ID
		}
		switch ev.Type {
		case "response.output_item.done":
			items = append(items, ev.Item)
		case "response.completed", "response.incomplete":
			if ev.Response != nil {
				res.Output, res.Usage = ev.Response.Output, ev.Response.Usage
				res.Status, res.IncompleteDetails = ev.Response.Status, ev.Response.IncompleteDetails
			}
			if res.Status == "" {
				res.Status = strings.TrimPrefix(ev.Type, "response.")
			}
		case "response.failed", "error":
			failed = ev.Message
			if failed == "" && ev.Error != nil {
				failed = ev.Error.Message
			}
			failed = cmp.Or(failed, "the model failed")
			if ev.Response != nil && ev.Response.Error != nil && ev.Response.Error.Message != "" {
				failed = ev.Response.Error.Message
			}
		}
		return nil
	})
	if failed != "" {
		return res, errors.New(failed)
	}
	if len(items) > 0 {
		res.Output = items
	}
	return res, nil
}

// recorder keeps a reply for a second look.
type recorder struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (r *recorder) Header() http.Header         { return r.header }
func (r *recorder) WriteHeader(status int)      { r.status = status }
func (r *recorder) Write(b []byte) (int, error) { return r.body.Write(b) }
