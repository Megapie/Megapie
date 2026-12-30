package gateway

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"math"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/usage"
)

// The gateway draws: /v1/images/generations and /v1/images/edits take
// OpenAI's images request and answer in its shape, whichever vendor draws.
// A model on an images API (gpt-image, dall-e, imagen, flux, seedream,
// qwen-image…) is asked there. OpenRouter uses its /images endpoint for
// those models; its chat image models (gemini-*-image, gpt-5-image) stay on
// chat completions with modalities. Gemini at Google is asked on its own
// generateContent.

// DrawAgent is the User-Agent magpie's generate_image tool adds to its own.
const DrawAgent = "magpie-image/1"

// drawTimeout is how long a vendor is given to draw: to answer, and to send
// all of its answer. It is Settings' Image generation timeout (neighbads on
// X: a slow image endpoint needs more than the 5 minutes it was fixed at),
// read as each request comes, in drawUnits.
func drawTimeout() time.Duration {
	return settings.Ref().ImageWait() / time.Minute * drawUnit
}

// drawUnit is a minute of drawTimeout: a test makes it shorter, rather than
// wait the minutes out.
var drawUnit = time.Minute

// drawWaitKey marks a request's context as a drawing's (or a video's),
// given the time it holds: the vendor is waited on for that long, past the
// 10 minutes upstreamTransport gives any other request to begin answering
// (an images API answers only once it has drawn), and what ran out of time
// says how long it was given.
type drawWaitKey struct{}

// drawWithin is ctx with d to draw in: its deadline, and the mark.
func drawWithin(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithValue(ctx, drawWaitKey{}, d), d)
}

// drawWaitOf is the time ctx was given to draw in, if it was.
func drawWaitOf(ctx context.Context) (time.Duration, bool) {
	d, ok := ctx.Value(drawWaitKey{}).(time.Duration)
	return d, ok
}

// givenTo says how long the drawing in ctx was given, or, for a request
// that isn't one, how long it ran since start.
func givenTo(ctx context.Context, start time.Time) time.Duration {
	if d, ok := drawWaitOf(ctx); ok {
		return d
	}
	return time.Since(start).Round(time.Second)
}

// maxDrawings is how many images one request may ask for.
const maxDrawings = 4

// GroupDraws reports whether the selected group has an image provider.
func GroupDraws(ref string) bool {
	_, ms, ok := drawingMembers(ref)
	if !ok {
		return false
	}
	for _, m := range ms {
		if drawsModel(m.Provider, m.Model) {
			return true
		}
	}
	return false
}

// GroupDrawsIn is GroupDraws for one group after another, with drawers as
// each on provider's Drawers(p) model ids keyed by provider id: each
// provider's models are scanned once for Drawers, not once per member of
// every group.
func GroupDrawsIn(drawers map[string]map[string]bool) func(ref string) bool {
	if len(drawers) == 0 {
		return func(string) bool { return false }
	}
	draws := func(p provider.Provider, model string) bool {
		ds := drawers[p.ID]
		if len(ds) == 0 {
			return false
		}
		_, id, _ := strings.Cut(ListedDrawer(p.ID+"/"+model), "/")
		return ds[id]
	}
	return func(ref string) bool {
		_, ms, ok := provider.FindDrawingGroup(ref, draws)
		if !ok {
			return false
		}
		for _, m := range ms {
			if draws(m.Provider, m.Model) {
				return true
			}
		}
		return false
	}
}

// drawingMembers is the routing group ref with its members ready now to
// draw on: FindGroup's, and also an image model of a provider whose picks
// leave it out among them, as the group's editor offers one beside the
// chat models (jzw690 on X).
func drawingMembers(ref string) (provider.Group, []provider.Member, bool) {
	return provider.FindDrawingGroup(ref, drawsModel)
}

// drawsModel is whether model is one of p's Drawers, a ChatGPT account's
// other GPT Image names as its one (ListedDrawer).
func drawsModel(p provider.Provider, model string) bool {
	_, id, _ := strings.Cut(ListedDrawer(p.ID+"/"+model), "/")
	return slices.ContainsFunc(Drawers(p), func(m catalog.Model) bool { return m.ID == id })
}

// resolveDrawing is the provider that draws with id, an image model or a
// routing group with one, and its own name of it. barred are the providers
// the agent asking may not use (barredFor).
func resolveDrawing(id string, barred ...string) (provider.Provider, string, bool) {
	if provider.IsGroupRef(id) {
		// its first member that draws: a group of image models only
		// isn't among the models agents are offered, which Resolve reads
		if _, ms, ok := drawingMembers(id); ok {
			for _, m := range ms {
				if drawsModel(m.Provider, m.Model) {
					return m.Provider, m.Model, true
				}
			}
		}
		return provider.Resolve(id)
	}
	if strings.Contains(id, "/") {
		if p, m, ok := provider.Resolve(id); ok {
			return p, m, true
		}
		// an image model of a key kept for them: Select none serves no
		// chat model, yet the key still draws (netube99 on X, minimax-cn)
		pid, model, _ := strings.Cut(id, "/")
		if p, err := provider.Find(pid); err == nil && p.On() && !p.DecideOnly() && drawsModel(*p, model) {
			return *p, model, true
		}
		return provider.Resolve(id)
	}
	// Prefer a listed provider, then an exact model over a family
	// match (#1857). A barred provider can only explain a refusal.
	all := provider.All()
	best, bestRank := -1, 6
	var model string
	for i := range all {
		p := &all[i]
		if !p.On() || p.DecideOnly() {
			continue
		}
		name := id
		exact := slices.ContainsFunc(Drawers(*p), func(m catalog.Model) bool { return m.ID == id })
		if !exact {
			if !drawsFamily(*p, id) {
				continue
			}
			name = drawnAs(*p, id)
		}
		rank := boolInt(!exact)
		if slices.Contains(barred, p.ID) {
			rank += 4
		} else if !p.OffersMedia(provider.KindImage, name) {
			rank += 2
		}
		if rank < bestRank {
			best, bestRank, model = i, rank, name
			if rank == 0 {
				break
			}
		}
	}
	if best >= 0 {
		return all[best], model, true
	}
	return provider.Resolve(id)
}

// drawnAs is the id p is asked to draw id, a bare name of the family
// (drawsFamily), by: the one p's own list names it by under a namespace
// (openai/gpt-image-2 for gpt-image-2, loscoy's relay, #4432), as p
// serves it, else id as asked.
func drawnAs(p provider.Provider, id string) string {
	for _, m := range Drawers(p) {
		if m.ID != id && strings.HasSuffix(m.ID, "/"+id) {
			return m.ID
		}
	}
	return id
}

// drawsFamily is whether a subscription whose image models magpie lists
// itself (codexDrawers, grokDrawers) draws id, a model of the family those
// are of: any grok-imagine-image* on a Grok subscription, any gpt-image-*
// on a ChatGPT account, and any gpt-image-* on a keyed relay at a Responses
// base (a Codex backend relay such as sub2api) whose own list draws one of
// that family already (#4432), by the name past the namespace its list may
// carry (openai/gpt-image-2, loscoy's). The vendor's newer ones work before
// magpie names them, as grok-imagine-video* do for videos; one it doesn't
// serve is refused by the vendor, in its own words. A relay needs to
// advertise a member of the requested family (TestRelayDrawingNoGPTImageClaimsNoneOfTheFamily).
func drawsFamily(p provider.Provider, id string) bool {
	switch {
	case drawsGrok(p):
		return strings.HasPrefix(id, grokDrawerFamily)
	case drawsCodex(p):
		return strings.HasPrefix(id, codexDrawerFamily)
	case drawsMuse(p):
		return strings.HasPrefix(id, "muse-image")
	case p.Account == nil && p.Base(provider.Responses) != "" && strings.HasPrefix(id, codexDrawerFamily):
		return slices.ContainsFunc(Drawers(p), func(m catalog.Model) bool {
			return strings.HasPrefix(m.ID[strings.LastIndexByte(m.ID, '/')+1:], codexDrawerFamily)
		})
	}
	return false
}

// The families of the image models a ChatGPT account and a Grok
// subscription draw with (drawsFamily).
const (
	codexDrawerFamily = "gpt-image-"
	grokDrawerFamily  = "grok-imagine-image"
)

// codexDrawers is the image model a ChatGPT account draws with, at its
// Codex backend's images API, as Codex CLI does (gpt-image-2 is the one it
// asks for). It is one: the backend picks the model itself, and answers
// gpt-image-2, gpt-image-2.5 and a made-up name alike with the same image
// (#1865), so listing 2.5 apart said there was a choice where there is
// none. A gpt-image-2.5 saved when it was listed still draws there
// (drawsFamily) and shows as this one (ListedDrawer).
var codexDrawers = []catalog.Model{
	{ID: "gpt-image-2", Name: "GPT Image", Released: "2026-01-01"},
}

// VendorPicksDrawer is whether p's vendor picks the image model itself,
// whichever is named: a ChatGPT account's images backend (#1865).
func VendorPicksDrawer(p provider.Provider) bool { return drawsCodex(p) }

// ListedDrawer is the listed image model a picked one (provider/model)
// stands for: a ChatGPT account's gpt-image-2.5, or any other GPT Image
// name, is its one GPT Image, as its backend draws the same for any name
// (#1865). ref itself otherwise, and when its provider isn't found. The
// pick itself is kept as it was saved, and draws as before.
func ListedDrawer(ref string) string {
	pid, id, ok := strings.Cut(ref, "/")
	if !ok || !strings.HasPrefix(id, codexDrawerFamily) || id == codexDrawer {
		return ref
	}
	p, err := provider.Find(pid)
	if err != nil || !drawsCodex(*p) {
		return ref
	}
	return pid + "/" + codexDrawer
}

// listsCantName is whether p's image models are ones magpie names itself
// (a ChatGPT account's GPT Image, a Grok subscription's Grok Imagine, a
// WorkBuddy plan's those its config lists), apart from its chat models:
// an account's own list of models (#474), picked in the editor from the
// chat models, can't name them, so it never bars one (heyiwei5 on X).
func listsCantName(p provider.Provider) bool {
	return drawsCodex(p) || drawsGrok(p) || drawsMuse(p) || drawsWorkBuddy(p)
}

// codexDrawer is the image model Codex CLI requests (#1865).
const codexDrawer = "gpt-image-2"

// grokDrawers are the image models a Grok subscription (SuperGrok, X Premium+)
// draws with, at the Imagine API of the backend Grok Build's image_gen tool
// calls: cli-chat-proxy.grok.com/v1/images/generations.
var grokDrawers = []catalog.Model{
	{ID: "grok-imagine-image", Name: "Grok Imagine"},
	{ID: "grok-imagine-image-quality", Name: "Grok Imagine Quality"},
}

// drawsGrok is whether p is a Grok subscription, which draws at the Imagine
// API of the backend Grok Build talks to: the built-in's, or the Grok
// plugin's, which signs what it is sent there as the built-in does.
func drawsGrok(p provider.Provider) bool {
	return p.Account != nil && (p.Account.Agent == "grok" || p.PluginProvider() == "grok") && p.Base(provider.Responses) != ""
}

// drawsCopilot is whether p is a GitHub Copilot account, whose image models
// (its /models entries that make images) draw at {api}/images/generations
// and /images/edits, as Copilot CLI's image_generation tool does.
func drawsCopilot(p provider.Provider) bool {
	return p.Account != nil && p.Account.Agent == "copilot"
}

// museDrawer is Meta's image model (Muse Image), which the Muse Code
// subscription's plans include and which draws on the Responses API, as
// Meta's image generation page shows: model muse-image-1.0, the picture in
// the answer's image_generation_call.
const museDrawer = "muse-image-1.0"

// drawsMuse is whether p is a Muse (Meta) subscription, a plugin's. The
// plugin signs POST /responses only, so it draws on that, not on the
// images endpoints.
func drawsMuse(p provider.Provider) bool {
	return p.Account != nil && p.PluginProvider() == "muse" && p.Base(provider.Responses) != ""
}

// drawsCodex is whether p is a ChatGPT account, which draws at its Codex
// backend's images API.
func drawsCodex(p provider.Provider) bool {
	return p.Account != nil && p.Account.Agent == "codex" && p.Base(provider.Responses) != ""
}

// Drawers are the models a provider can draw with: its catalogs' models
// that make images, those its own model list names that do, those of its
// own picks named for images, and those the user said draw (#1399), less
// those they said make videos; a ChatGPT account's GPT Image, a Grok
// subscription's Grok Imagine, a WorkBuddy plan's those its config lists.
func Drawers(p provider.Provider) []catalog.Model { return DrawersOf(p, p.Available) }

// DrawersOf is Drawers with p's model list from avail, called only when
// it is wanted: the Providers page has each provider's list at hand, and
// reading it again for each was 15 MB of what twenty window polls
// allocated. What avail gives is only read.
func DrawersOf(p provider.Provider, avail func() []catalog.Model) []catalog.Model {
	if drawsWorkBuddy(p) {
		return wbDrawers(p)
	}
	if drawsMuse(p) {
		return []catalog.Model{{ID: museDrawer, Name: "Muse Image", Provider: p.ID}}
	}
	if drawsCodex(p) || drawsGrok(p) {
		out := slices.Clone(codexDrawers)
		if drawsGrok(p) {
			out = slices.Clone(grokDrawers)
		}
		for i := range out {
			out[i].Provider = p.ID
		}
		return out
	}
	if drawsCopilot(p) {
		// the image models the account's /models lists (Copilot CLI's GPT
		// Image 2.5 Flare), drawn at its /images API
		out := catalog.LiveDrawers(p.ID)
		for i := range out {
			out[i].Provider = p.ID
		}
		return out
	}
	if googleAccount(p) {
		// the image models a Google sign-in lists (Antigravity's
		// gemini-3.1-flash-image), which draw on Code Assist (#757)
		var out []catalog.Model
		for _, m := range avail() {
			if catalog.DrawsID(m.ID) {
				m.Provider = p.ID
				out = append(out, m)
			}
		}
		return out
	}
	if p.IsPlugin() {
		// a plugin in front of an OpenAI-compatible API: the image models
		// its list names that draw on the images API, sent through its
		// fetch under the base its chat goes to (01huadalang on Discord:
		// the SenseNova plugin's sensenova-u1.5-lite)
		// A model the plugin speaks Gemini's API to (@ai-sdk/google) draws
		// as a Google sign-in's do, on generateContent asking for images,
		// when it says it gives images or is named for them (XYenon's
		// Google AI Studio plugin).
		var out []catalog.Model
		for _, m := range avail() {
			if k := p.ModelKind(m.ID); k != "" && k != provider.KindImage {
				continue
			}
			// or one the plugin says gives images alone, whatever its name
			// (maonekone on Discord)
			if (catalog.DrawsID(m.ID) && catalog.ImagesAPI(m.ID) || imagesOnly(m.OutputModalities)) && p.PluginOpenAICompatible(m.ID) ||
				pluginDrawsGemini(p, m.ID) && (catalog.DrawsID(m.ID) || slices.Contains(m.OutputModalities, "image")) {
				m.Provider = p.ID
				out = append(out, m)
			}
		}
		return out
	}
	// any other subscription is asked through its agent's own API, which
	// draws nothing magpie can ask for yet. A Responses-only relay (a Codex
	// backend such as sub2api) has no chat base but serves the images API
	// under the same root as its Responses endpoint, so it draws all the same.
	if p.Account != nil || (p.Base(provider.Chat) == "" && p.Base(provider.Responses) == "" && !p.IsVertex()) {
		return nil
	}
	if p.VertexExpress() {
		// an express-mode key is served Gemini alone, so its Gemini image
		// models alone draw (#7263)
		return slices.DeleteFunc(drawersOf(p), func(m catalog.Model) bool { return !vertexDrawsGemini(p, m.ID) })
	}
	return drawersOf(p)
}

// drawersOf is DrawersOf for a provider of keys (or Vertex AI): its plan's,
// its catalogs', the live lists', and the image models the user named.
func drawersOf(p provider.Provider) []catalog.Model {
	out := p.PlanDrawers()
	if filmsMiniMax(p) {
		// a MiniMax key's image-01 models, which no list names
		out = append(out, minimaxDrawers(p)...)
	}
	have := make(map[string]bool, len(out))
	for _, m := range out {
		have[m.ID] = true
	}
	for _, c := range p.Catalogs() {
		for _, m := range catalog.Drawers(c) {
			if !have[m.ID] {
				have[m.ID] = true
				out = append(out, m)
			}
		}
	}
	live := catalog.LiveDrawersShared(p.ID)
	out = slices.Grow(out, len(live))
	for _, m := range live {
		if !have[m.ID] {
			have[m.ID] = true
			m.Provider = p.ID
			out = append(out, m)
		}
	}
	for _, id := range p.Models {
		if !have[id] && catalog.DrawsID(id) {
			have[id] = true
			out = append(out, catalog.Model{ID: id, Provider: p.ID})
		}
	}
	if p.IsCloudflareAI() {
		// no model whose request magpie doesn't know, which a catalog may name
		out = slices.DeleteFunc(out, func(m catalog.Model) bool { takes, _ := p.DrawsOnCloudflare(m.ID); return takes == "" })
	}
	// those the user said draw, whatever their list or name says, and
	// none they said makes videos or speech (#1399)
	for _, id := range p.KindModels(provider.KindImage) {
		if !have[id] {
			have[id] = true
			out = append(out, kindModel(p, id))
		}
	}
	return slices.DeleteFunc(out, func(m catalog.Model) bool {
		k := p.ModelKind(m.ID)
		return k != "" && k != provider.KindImage
	})
}

// OfferedDrawers omits unticked models. An explicit provider/model
// request can still draw with one (#11839).
func OfferedDrawers(p provider.Provider) []catalog.Model {
	return offeredOf(Drawers(p), p.DrawerHidden)
}

func offeredOf(ms []catalog.Model, hidden func(string) bool) []catalog.Model {
	gone := func(m catalog.Model) bool {
		return hidden(m.ID)
	}
	if !slices.ContainsFunc(ms, gone) {
		return ms
	}
	return slices.DeleteFunc(slices.Clone(ms), gone)
}

// DrawerHidden checks the provider's selection using the listed model name.
func DrawerHidden(ref string) bool {
	pid, id, ok := strings.Cut(ListedDrawer(ref), "/")
	if !ok {
		return false
	}
	p, err := provider.Find(pid)
	return err == nil && p.DrawerHidden(id)
}

// kindModel is p's model id, one the user said makes images or videos
// (provider.SetModelKind), as its list names it.
func kindModel(p provider.Provider, id string) catalog.Model {
	all, _ := catalog.LiveAll(p.ID)
	for _, m := range append(p.Available(), all...) {
		if m.ID == id {
			m.Provider = p.ID
			return m
		}
	}
	return catalog.Model{ID: id, Provider: p.ID}
}

// picture is an image sent along to draw from, or one drawn.
type picture struct {
	Mime string
	Data []byte
	URL  string // an image the vendor keeps, when it gave no bytes
}

func (p picture) dataURL() string {
	if p.URL != "" {
		return p.URL
	}
	return "data:" + p.Mime + ";base64," + base64.StdEncoding.EncodeToString(p.Data)
}

// drawing is one images request, whichever shape it came in.
type drawing struct {
	Model, Prompt, Size, Quality, Background, Format string
	// Complexity is GPT Image 2.6's complexity (low, medium, high): sent
	// as given to an images API that takes OpenAI's fields, never to a
	// ChatGPT account's, whose backend ignores it
	Complexity string
	// Want is the response_format the caller asked for: with "b64_json"
	// an image a vendor gave only a URL for is fetched (inline)
	Want   string
	N      int
	Images []picture // to edit, or draw from
	Mask   *picture
	// Markup is OpenAI's markup layer: a transparent PNG laid over the
	// first image to steer the edit, never beside a Mask (#5364)
	Markup *picture
	// Extra are the request's fields magpie doesn't read, which a
	// vendor's own images API that takes them is sent as they came
	// (Ark's sequential_image_generation, optimize_prompt_options,
	// watermark…; drawingRead). Form: they came in a multipart form, as
	// text.
	Extra map[string]any
	Form  bool
	// Tier is the resolution asked (1K, 2K, 4K; draw_tier.go): the
	// request's resolution, or a tier given as size. "" for the model's own,
	// as with a WIDTHxHEIGHT size, which is the size asked
	Tier string
}

// shape is d's size without a tier given as size: a ratio, WIDTHxHEIGHT,
// or "".
func (d drawing) shape() string {
	if tierOf(d.Size) != "" {
		return ""
	}
	return d.Size
}

// drawingRead are the fields of an images request magpie reads itself.
var drawingRead = []string{"model", "prompt", "size", "quality", "complexity", "background", "output_format", "response_format", "n", "image", "image[]", "images", "mask", "markup", "user", "resolution"}

// extraOf keeps v as one of d's Extra under k, unless magpie reads k.
func (d *drawing) extraOf(k string, v any) {
	if slices.Contains(drawingRead, k) {
		return
	}
	if d.Extra == nil {
		d.Extra = map[string]any{}
	}
	d.Extra[k] = v
}

// drawn is what a vendor gave back.
type drawn struct {
	Images  []picture
	Text    string // what a chat model said besides
	Revised string // the prompt as an images API rewrote it
	Input   int
	Output  int
	// Tokens are an images API's tokens by part, as a media price counts
	// them (catalog.MediaPart), when it said them; textIn is its input
	// tokens when it didn't say what they were of
	Tokens catalog.MediaUse
	textIn int
}

// drawTokens is gpt-image's split of a call's tokens.
type drawTokens struct {
	Text  int `json:"text_tokens"`
	Image int `json:"image_tokens"`
}

// drawnUse is what a drawing used, as its price counts it: the images it
// drew and was given to draw from, its tokens by part where its answer
// said them, at the size asked (a price by the resolution: "2K").
func drawnUse(d drawing, out drawn) catalog.MediaUse {
	var u catalog.MediaUse
	for k, n := range out.Tokens.Of {
		u.Set(k, n)
	}
	if out.textIn > 0 && len(d.Images) == 0 {
		u.Set(catalog.MediaPart("text", "input", ""), float64(out.textIn))
		u.Set(catalog.MediaPart("image", "input", ""), 0)
	}
	u.Set(catalog.MediaPart("image", "output", catalog.UnitImage), float64(len(out.Images)))
	u.Set(catalog.MediaPart("image", "input", catalog.UnitImage), float64(len(d.Images)))
	u.Resolution = d.Size
	return u
}

func (s *Server) images(edit bool) http.HandlerFunc {
	return s.imagesWithDefaultFormat(edit, "")
}

// imagesAsked is images for /v1/images as a caller asks it over HTTP,
// Codex's image tool among them (codexImageFormat). magpie's own image
// tool asks images itself, and reads a URL.
func (s *Server) imagesAsked(edit bool) http.HandlerFunc {
	return s.imagesIn(edit, codexImageFormat)
}

// imagesWithDefaultFormat is images on a route that only Codex asks.
func (s *Server) imagesWithDefaultFormat(edit bool, format string) http.HandlerFunc {
	return s.imagesIn(edit, func(*http.Request, string) string { return format })
}

// imagesIn draws, with the response_format a request that names none is
// answered in. Codex decodes b64_json even when it omits response_format:
// its default is applied after parsing, so large edits need no extra copy
// of the body.
func (s *Server) imagesIn(edit bool, format func(r *http.Request, model string) string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		inputBody, admitted := s.requestBody(w, r, provider.Chat)
		if !admitted {
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(inputBody))
		defer func() {
			if r.MultipartForm != nil {
				r.MultipartForm.RemoveAll()
			}
		}()
		start := time.Now()
		d, err := readDrawing(r)
		if err != nil {
			writeError(w, provider.Chat, 400, err.Error())
			return
		}
		if d.Want == "" {
			d.Want = format(r, d.Model)
		}
		if edit && len(d.Images) == 0 {
			writeError(w, provider.Chat, 400, "an edit needs the image to edit")
			return
		}
		who := callerOf(r)
		call := Call{Time: start, From: provider.Chat, Agent: who.agent, Via: who.via, Model: d.Model, headers: headerLogOf(r.Context())}
		usage.Saw(agentOf(r))
		// every fail is before any provider is asked: magpie's own refusal
		fail := func(code int, msg string) {
			call.Status, call.Error, call.Millis = code, msg, time.Since(start).Milliseconds()
			writeError(w, provider.Chat, code, msg)
			call.refused = true
			s.record(call)
		}
		if strings.TrimSpace(d.Model) == "" {
			fail(400, "model is required")
			return
		}
		route := sideRequest{kind: provider.KindImage, operation: "generate_content"}
		ok := route.resolveMediaGroup(d.Model)
		if !ok {
			route.p, route.model, ok = s.drawingModel(r, d.Model)
		}
		if !ok {
			if off, isOff := provider.SwitchedOff(d.Model); isOff && nameTold(r, d.Model) {
				fail(404, switchedOff(off, d.Model))
				return
			}
			fail(404, fmt.Sprintf("MegaPie knows no model %q to draw with", d.Model))
			return
		}
		side := s.planSide(w, r, &call, route)
		if side == nil {
			return
		}
		r = side.r
		d.Extra = heldExtra(r, side.members, d.Extra)
		ctx, cancel := drawWithin(r.Context(), drawTimeout())
		defer cancel()
		c, reply := askSide(ctx, side, func(ctx context.Context, c *candidate) sideReply[drawn] {
			return s.askDraw(ctx, c, d)
		})
		p, model := c.p, c.model
		out, err := reply.value, reply.err
		side.heard.into(w.Header())
		call.Usage.Input, call.Usage.Output = out.Input, out.Output
		var cost *float64 // by the image, or its tokens by part (tmr11235 on X)
		if err == nil {
			cost = mediaCost(p, model, start, drawnUse(d, out))
		}
		side.record(&c, cost)
		if err != nil {
			side.writeError(w)
			return
		}
		// asked for the image itself, one the vendor keeps at a URL is
		// fetched through the vendor's proxy (#1576: the 4K image a relay
		// drew in 40 s was lost to generate_image's own download), from
		// public addresses or the vendor's own host only: the URL is in
		// its answer, which the request can steer (vendorClient). One
		// that can't be fetched is answered by its URL all the same, never
		// dropped: it is drawn, and paid for.
		data := make([]map[string]any, 0, len(out.Images))
		var fetched AnswerImages
		for _, im := range out.Images {
			if im.URL != "" && inline(d.Want) {
				if b, mt, err := fetched.Fetch(p.Via(provider.WithModel(r.Context(), p.ID, model)), vendorClient(p), im.URL); err == nil {
					im = picture{Mime: mt, Data: b}
				} else if s.debug {
					log.Printf("images: %s's image at %s is answered by its URL: %v", p.ID, im.URL, err)
				}
			}
			e := map[string]any{}
			if im.URL != "" {
				e["url"] = im.URL
			} else {
				e["b64_json"] = base64.StdEncoding.EncodeToString(im.Data)
				e["mime_type"] = im.Mime
			}
			if out.Revised != "" {
				e["revised_prompt"] = out.Revised
			}
			data = append(data, e)
		}
		res := map[string]any{"created": start.Unix(), "model": p.ID + "/" + model, "data": data,
			"usage": map[string]int{"input_tokens": out.Input, "output_tokens": out.Output, "total_tokens": out.Input + out.Output}}
		if out.Text != "" {
			res["text"] = out.Text
		}
		writeJSON(w, 200, res)
	}
}

func vendorSaid(text string) string {
	if text = strings.TrimSpace(text); text == "" {
		return ""
	}
	if len(text) > 300 {
		text = text[:300] + "…"
	}
	return ": " + text
}

// readDrawing reads an images request: JSON, or the multipart form OpenAI's
// edits take.
func readDrawing(r *http.Request) (drawing, error) {
	var d drawing
	var resolution string
	ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if ct == "multipart/form-data" {
		if err := r.ParseMultipartForm(64 << 20); err != nil {
			return d, err
		}
		f := r.MultipartForm
		get := func(k string) string {
			if v := f.Value[k]; len(v) > 0 {
				return strings.TrimSpace(v[0])
			}
			return ""
		}
		d.Model, d.Prompt, d.Size, d.Quality, d.Background, d.Format, d.Want = get("model"), get("prompt"), get("size"), get("quality"), get("background"), get("output_format"), get("response_format")
		d.N, _ = strconv.Atoi(get("n"))
		d.Complexity = get("complexity")
		d.Form = true
		resolution = get("resolution")
		for k := range f.Value {
			d.extraOf(k, get(k))
		}
		for _, k := range []string{"image", "image[]"} {
			for _, fh := range f.File[k] {
				pic, err := readPart(fh)
				if err != nil {
					return d, err
				}
				d.Images = append(d.Images, pic)
			}
		}
		if fhs := f.File["mask"]; len(fhs) > 0 {
			pic, err := readPart(fhs[0])
			if err != nil {
				return d, err
			}
			d.Mask = &pic
		}
		if fhs := f.File["markup"]; len(fhs) > 0 {
			pic, err := readPart(fhs[0])
			if err != nil {
				return d, err
			}
			d.Markup = &pic
		}
	} else {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return d, err
		}
		body = onceNamed(body)
		var in struct {
			Model          string          `json:"model"`
			Prompt         string          `json:"prompt"`
			Size           string          `json:"size"`
			Quality        string          `json:"quality"`
			Complexity     string          `json:"complexity"`
			Background     string          `json:"background"`
			Format         string          `json:"output_format"`
			N              int             `json:"n"`
			Image          json.RawMessage `json:"image"`
			Images         json.RawMessage `json:"images"`
			Mask           json.RawMessage `json:"mask"`
			Markup         json.RawMessage `json:"markup"`
			ResponseFormat string          `json:"response_format"`
			Resolution     any             `json:"resolution"`
		}
		if err := json.Unmarshal(body, &in); err != nil {
			return d, fmt.Errorf("the request isn't JSON: %v", err)
		}
		d = drawing{Model: in.Model, Prompt: in.Prompt, Size: in.Size, Quality: in.Quality, Complexity: strings.TrimSpace(in.Complexity), Background: in.Background, Format: in.Format, Want: strings.TrimSpace(in.ResponseFormat), N: in.N}
		if in.Resolution != nil {
			resolution = fmt.Sprint(in.Resolution)
		}
		var all map[string]any
		json.Unmarshal(body, &all)
		for k, v := range all {
			d.extraOf(k, v)
		}
		for _, raw := range []json.RawMessage{in.Image, in.Images} {
			for _, src := range imageSources(raw) {
				pic, err := pictureOf(src)
				if err != nil {
					return d, err
				}
				d.Images = append(d.Images, pic)
			}
		}
		if srcs := imageSources(in.Mask); len(srcs) > 0 {
			pic, err := pictureOf(srcs[0])
			if err != nil {
				return d, err
			}
			d.Mask = &pic
		}
		if srcs := imageSources(in.Markup); len(srcs) > 0 {
			pic, err := pictureOf(srcs[0])
			if err != nil {
				return d, err
			}
			d.Markup = &pic
		}
	}
	if d.Mask != nil && d.Markup != nil {
		return d, errors.New("give a mask or a markup layer, not both: an edit takes one")
	}
	d.Model = strings.TrimSpace(d.Model)
	// Ark's layer_decomposition splits the image it is given into layers,
	// and takes no prompt
	if strings.TrimSpace(d.Prompt) == "" && (d.Extra["layer_decomposition"] == nil || len(d.Images) == 0) {
		return d, errors.New("say what to draw in prompt")
	}
	if err := d.settleTier(resolution); err != nil {
		return d, err
	}
	if d.N <= 0 {
		d.N = 1
	}
	if d.N > maxDrawings {
		return d, fmt.Errorf("n is at most %d", maxDrawings)
	}
	return d, nil
}

// imageSources are the images a JSON field gives: a URL, {"image_url": …},
// or a list of either.
func imageSources(raw json.RawMessage) []string {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return []string{one}
	}
	var obj struct {
		ImageURL json.RawMessage `json:"image_url"`
		URL      string          `json:"url"`
	}
	if json.Unmarshal(raw, &obj) == nil && (len(obj.ImageURL) > 0 || obj.URL != "") {
		if obj.URL != "" {
			return []string{obj.URL}
		}
		return imageSources(obj.ImageURL)
	}
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) == nil {
		var out []string
		for _, e := range list {
			out = append(out, imageSources(e)...)
		}
		return out
	}
	return nil
}

// pictureOf is the image at a data: URL, or an http one left for the vendor
// to fetch.
func pictureOf(src string) (picture, error) {
	src = strings.TrimSpace(src)
	if rest, ok := strings.CutPrefix(src, "data:"); ok {
		meta, data, ok := strings.Cut(rest, ",")
		if !ok || !strings.HasSuffix(meta, ";base64") {
			return picture{}, errors.New("an image's data: URL must be base64")
		}
		b, err := base64.StdEncoding.DecodeString(data)
		if err != nil {
			return picture{}, fmt.Errorf("an image's data: URL isn't base64: %v", err)
		}
		return picture{Mime: strings.TrimSuffix(meta, ";base64"), Data: b}, nil
	}
	if strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://") {
		return picture{URL: src}, nil
	}
	return picture{}, errors.New("an image is a data: or http(s) URL")
}

func readPart(fh *multipart.FileHeader) (picture, error) {
	f, err := fh.Open()
	if err != nil {
		return picture{}, err
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil {
		return picture{}, err
	}
	mt := fh.Header.Get("Content-Type")
	if mt == "" || mt == "application/octet-stream" {
		mt = http.DetectContentType(b)
	}
	return picture{Mime: mt, Data: b}, nil
}

// drawVia is the API a model draws on at a provider.
type drawVia int

const (
	viaImages drawVia = iota // /images/generations, /images/edits
	viaChat                  // chat completions with modalities
	viaGemini                // Google's own generateContent
)

func (v drawVia) String() string {
	return [...]string{"images API", "chat completions", "generateContent"}[v]
}

func isGoogle(p provider.Provider) bool {
	return provider.HostOf(p.Base(provider.Chat)) == "generativelanguage.googleapis.com"
}

// vertexGeminiDrawer is model as Vertex AI's generateContent names it,
// when p is Vertex AI and model is a Gemini model that draws there
// (gemini-3.1-flash-image, gemini-nano-banana-2.1): with no google/ or
// models/ before it, which a user who wrote the id as a relay names it
// put there (#7263). Such a model draws on
// …/publishers/google/models/<model>:generateContent at the project, or
// at the global endpoint for an express-mode key, never on the
// OpenAI-compatible chat completions Vertex AI serves its partner models
// on, which answers with no picture magpie can read. A partner model
// (publisher/model), Claude and an Imagen, which draws on :predict, are
// not such models; "" and false for every provider but Vertex AI.
func vertexGeminiDrawer(p provider.Provider, model string) (string, bool) {
	if !p.IsVertex() {
		return "", false
	}
	bare := strings.TrimPrefix(strings.TrimPrefix(model, "google/"), "models/")
	if bare == "" || provider.VertexPartner(bare) || provider.VertexClaude(bare) || catalog.ImagesAPI(bare) || !strings.Contains(strings.ToLower(bare), "gemini") {
		return "", false
	}
	return bare, true
}

// vertexDrawsGemini is whether model draws on Vertex AI's generateContent
// at p (vertexGeminiDrawer).
func vertexDrawsGemini(p provider.Provider, model string) bool {
	_, ok := vertexGeminiDrawer(p, model)
	return ok
}

func isOpenRouter(p provider.Provider) bool {
	return provider.HostOf(p.Base(provider.Chat)) == "openrouter.ai"
}

// viaFor is where model is best asked to draw at p.
func viaFor(p provider.Provider, model string) drawVia {
	switch {
	case p.IsRemoteMagpie():
		// another magpie's images API asks the model's vendor the way
		// that model draws there
		return viaImages
	case drawsMiniMax(p, model):
		// MiniMax's image_generation, which drawImages asks (rocbomb123 on X)
		return viaImages
	case p.IsCloudflareAI():
		// Workers AI's /ai/run, which drawImages asks: it draws on nothing else
		return viaImages
	case isGoogle(p) && strings.Contains(strings.ToLower(model), "gemini"):
		return viaGemini
	case vertexDrawsGemini(p, model):
		return viaGemini
	case p.ModelKind(model) == provider.KindImage:
		// one the user said is an image model is asked at the images API
		// first, as the editor's Makes: Image model says (a relay's
		// jimeng-4.0 isn't named for one); a provider without that API
		// (404, 405) has it drawn on chat completions, as draw falls back
		return viaImages
	case isOpenRouter(p):
		if catalog.ImagesAPI(model) || answersInImages(p, model) {
			return viaImages
		}
		return viaChat
	case catalog.ImagesAPI(model), p.IsPlugin() && pluginImagesOnly(p, model):
		return viaImages
	}
	return viaChat
}

// imagesOnly is whether a model's output modalities are images and no text.
func imagesOnly(out []string) bool {
	return slices.Contains(out, "image") && !slices.Contains(out, "text")
}

// pluginImagesOnly is whether p, a plugin, lists model as giving images
// alone: it draws at the images API, as one named for it does.
func pluginImagesOnly(p provider.Provider, model string) bool {
	return slices.ContainsFunc(p.Available(), func(m catalog.Model) bool { return m.ID == model && imagesOnly(m.OutputModalities) })
}

// answersInImages is whether p's fetched list says model answers with images
// and no text: OpenRouter's Recraft, Riverflow, Krea and MAI Image, whose ids
// name no images API, draw at its /images as FLUX and Seedream do, and only
// its chat image models (Nano Banana, GPT-5 Image) answer in chat.
func answersInImages(p provider.Provider, model string) bool {
	// a drawing request's look, once, through the image models alone
	for _, m := range catalog.LiveDrawersShared(p.ID) {
		if m.ID == model && slices.Contains(m.OutputModalities, "image") && !slices.Contains(m.OutputModalities, "text") {
			return true
		}
	}
	return false
}

// A vendor's moderation refusal can move to another member, but
// there's no reason to send the same prompt to its other accounts.
func (s *Server) askDraw(ctx context.Context, c *candidate, d drawing) sideReply[drawn] {
	out, code, err := s.draw(ctx, c.p, c.model, d)
	err = mediaError(&c.p, err)
	if err == nil && len(out.Images) == 0 {
		code, err = http.StatusBadGateway, errors.New(c.model+" drew nothing"+vendorSaid(c.p.MaskError(out.Text)))
	}
	got := sideReply[drawn]{value: out, status: code, err: err}
	if err == nil {
		servedSideKey(c)

		return got
	}
	if ctx.Err() != nil {
		return got
	}
	failure := c.sideFailure(code, []byte(err.Error()))
	if failure == nil {
		return got
	}
	if mediaRefused(code, err) {
		got.retry, got.drop, got.fail = true, c.sameModelAs, failRefused
		return got
	}
	restDrawer(c, code, failure.errorText)
	s.restSuspendedSide(c, code, err.Error())
	if drawingQueued(c.p, code, err) {
		got.drop = func(other *candidate) bool { return sameQueue(other, c) }
	}
	got.retry = accountRefusedDrawing(code) || keyLacksModel(code, err) ||
		keyRefused(code, failure.sample) || c.p.AccountOverdue(code, failure.words)
	if !got.retry && failure.retryable {
		got.retry, got.drop = true, c.sameModelAs
	}
	return got
}

// restDrawer rests the image model on c's account when the account is out
// of its quota for it, until the reset the refusal names (Antigravity's
// "Your quota will reset after 3h19m30s.", resetsAt), or a ChatGPT
// account's image window's as its headers told it (imageHeardOf), else
// quotaRest; a 429 the headers said came with that window full is out of
// quota whatever its words. Only the model rests (restID), never the
// account: its text models draw on allowances of their own. The next
// drawing then asks the accounts that still have it first (restLast in
// candidates), and a chat on that image model goes past it too, where
// before every drawing asked the spent account first again (01huadalang
// on Discord). A failure of any other kind rests nothing, as before: a
// key, a request refused, a vendor down; nor does any on a provider set
// never to rest for a limit (LimitRestOff). An Azure key's 401 after it
// answered is the key's subscription suspended, rested apart
// (restSuspendedSide).
func restDrawer(c *candidate, code int, text errorText) {
	if c.p.Account == nil || c.p.LimitRestOff || c.model == "" || c.off {
		return
	}
	now := time.Now()
	agent, user := c.p.Account.UsageAgent(), c.p.Account.User
	// the image window a ChatGPT account's reply told (#6412)
	heard, told := imageHeardOf(agent, user, now)
	told = told && strings.HasPrefix(c.model, codexDrawerFamily)
	if text.failure(code) != failQuota && (code != http.StatusTooManyRequests || !told || heard.Used < 100) {
		// a 429 whose words read as a short rate limit ("image limit
		// reached") is the allowance's when the headers said it is full
		return
	}
	r := Rest{Why: failQuota, Status: code, By: "quota", Key: c.restID(), Model: c.model,
		agent: agent, user: user, said: string(text.raw)}
	d := quotaRest
	if w := text.resetsAt(now); w > 0 {
		d, r.By = min(w, longestQuota), "resets"
	} else if told {
		// a ChatGPT image refusal whose body names no reset: its window's,
		// as the reply's headers told it, not quotaRest's guess
		d, r.By = min(heard.Resets.Sub(now), longestQuota), "resets"
	}
	if most := c.p.LimitRestMost(); most > 0 {
		d = min(d, most) // the most the user set a limit rests it (#1421)
	}
	r.Until = onWall(now.Add(d))
	restingUntil.Lock()
	restingUntil.m[r.Key] = r.Until
	restingUntil.note[r.Key] = r
	restingUntil.Unlock()
}

// saidStatus is the status an error said inside a drawing's 200 stands
// for, which askDraw goes by: Antigravity tells a model's quota used
// up as the stream's error event as well as a 429 ("You have exhausted
// your capacity on this model. Your quota will reset after 3h19m30s."),
// and told as a 502 it ended the drawing on the spent account while the
// next one had its quota (01huadalang on Discord). Out of quota, or
// rate limited, it is the 429 it would have been; out of credit, the 402;
// anything else the 502 it was, which asks no other account.
func saidStatus(msg string) int {
	b := wordsOf([]byte(msg))
	switch {
	case usedUpWords.Match(b), quotaCodes.Match(b), rateWords.Match(b):
		return http.StatusTooManyRequests
	case creditWords.Match(b):
		return http.StatusPaymentRequired
	}
	return http.StatusBadGateway
}

// keyLacksModel says a vendor answered 404 that the model isn't one this
// key or account serves: a relay's "Model "gpt-image-2" is not supported by
// any configured account in this group" for a key of its text models
// alone, while the provider's next key serves it (#1657). The next is
// asked; a bare 404, a wrong address, is the request's and asks none.
func keyLacksModel(code int, err error) bool {
	return code == http.StatusNotFound && err != nil && modelRefused(code, []byte(err.Error()))
}

// mediaRefusal is a drawing's or a video's HTTP error whose body is the
// vendor's safety filter refusing the request (policyRefusal), kept for
// mediaRefused: the error's text keeps the vendor's message alone, not
// the code (moderation_blocked, content_policy_violation, Ark's
// InputTextSensitiveContentDetected) that says it is one.
type mediaRefusal struct{ error }

func (e mediaRefusal) Unwrap() error { return e.error }

// mediaRefused says a drawing or a video failed for the vendor's content
// moderation turning the request's prompt or images away: its error
// object's code or message as policyRefusal reads it (mediaRefusal), or
// its message's moderation words (moderationSaid) where a path kept the
// words alone. It is the content at that vendor, not the account: a
// group's next member is asked, as a chat's refusal goes on (failRefused),
// and nobody rests (#11111, tianxia3111: a relay's 400 "image content
// moderation rejected (policy violation 1/15)" ended the group at its
// first member). A 400 for a malformed request says neither, and still
// ends it.
func mediaRefused(code int, err error) bool {
	if err == nil || code < 400 {
		return false
	}
	var r mediaRefusal
	return errors.As(err, &r) || moderationSaid(err.Error())
}

// accountRefusedDrawing says a failure to draw was the account's — its
// sign-in, its plan, its allowance — not the request's, so another
// account of the subscription may draw it.
func accountRefusedDrawing(code int) bool {
	switch code {
	case http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden, http.StatusTooManyRequests:
		return true
	}
	return false
}

func (s *Server) draw(ctx context.Context, p provider.Provider, model string, d drawing) (drawn, int, error) {
	// the headers the user gave the image model
	ctx = provider.WithModel(ctx, p.ID, model)
	if drawsWorkBuddy(p) {
		return s.drawWorkBuddy(ctx, p, model, d)
	}
	if drawsMuse(p) {
		return s.drawMuse(ctx, p, model, d)
	}
	if drawsCodex(p) || drawsGrok(p) {
		return s.drawImages(ctx, p, model, d)
	}
	if drawsCopilot(p) {
		return s.drawImages(ctx, p, model, d)
	}
	if googleAccount(p) || pluginDrawsGemini(p, model) {
		return s.drawCodeAssist(ctx, p, model, d)
	}
	if vertexDrawsGemini(p, model) {
		// on generateContent, which an express-mode key, with no chat
		// completions at all, is served too (#7263)
		return s.drawGemini(ctx, p, model, d)
	}
	if p.Base(provider.Chat) == "" && p.Base(provider.Responses) == "" {
		return drawn{}, 400, fmt.Errorf("%s can't draw: MegaPie draws only through an OpenAI-compatible API, and %s has none", p.Name, p.Name)
	}
	via := viaFor(p, model)
	out, code, err := s.drawOn(ctx, p, model, d, via)
	if err == nil || via == viaGemini || p.PassesStatus(code) {
		return out, code, err
	}
	redirect := pointsAway(via, code, err)
	missing := (code == 404 || code == 405) && !(via == viaImages && (isOpenRouter(p) || p.IsCloudflareAI()))
	if missing || redirect {
		other := viaChat
		if via == viaChat {
			other = viaImages
		}
		// the vendor named the other API: its answer there is the one to
		// tell, not the refusal that sent the request on
		if o, c, e := s.drawOn(ctx, p, model, d, other); e == nil || redirect || p.PassesStatus(c) {
			return o, c, e
		}
	}
	return out, code, err
}

// pointsAway is whether a vendor turned a drawing away on one API with
// words that send it to the other: a 400 on chat completions saying "Use
// /v1/images/generations" (Agnes, #1837), a relay's 403 whose keys reach
// the images API alone and says so (#8958), or one on the images API
// naming chat completions. The model is then asked there, as when the API
// it was asked on isn't served at all (404, 405). A 403 that names no
// other API stays the answer.
func pointsAway(via drawVia, code int, err error) bool {
	if code != http.StatusBadRequest && code != http.StatusUnprocessableEntity && code != http.StatusForbidden {
		return false
	}
	if via == viaChat {
		return catalog.PointsToImagesAPI(err.Error())
	}
	return catalog.PointsToChat(err.Error())
}

func (s *Server) drawOn(ctx context.Context, p provider.Provider, model string, d drawing, via drawVia) (drawn, int, error) {
	switch via {
	case viaGemini:
		return s.drawGemini(ctx, p, model, d)
	case viaChat:
		return s.drawChat(ctx, p, model, d)
	}
	return s.drawImages(ctx, p, model, d)
}

// send posts to the vendor and reads its answer; a failure's code is the
// vendor's, with its own message.
func (s *Server) send(ctx context.Context, p provider.Provider, url, contentType string, body []byte, sign bool) ([]byte, int, error) {
	return s.sendAs(ctx, p, http.MethodPost, url, contentType, body, sign)
}

// sendAs is send with the method: a video's progress is asked with a GET.
func (s *Server) sendAs(ctx context.Context, p provider.Provider, method, url, contentType string, body []byte, sign bool) ([]byte, int, error) {
	return s.sendWith(ctx, p, method, url, contentType, body, sign, nil)
}

// sendWith is sendAs with headers of the vendor's own besides.
func (s *Server) sendWith(ctx context.Context, p provider.Provider, method, url, contentType string, body []byte, sign bool, extra http.Header) ([]byte, int, error) {
	ctx = p.Via(ctx)
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		return nil, 500, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	// magpie's, or the agent's own where the provider passes it on (#1851)
	stampUA(ctx, p, req.Header)
	if p.IsRemoteMagpie() {
		req.Header.Set("User-Agent", "magpie/"+Version)
		passOnCaller(ctx, req)
		passOnUA(req, callerUA(ctx))
		if err := passOnHold(ctx, req, p); err != nil {
			return nil, http.StatusForbidden, err
		}
	}
	if sign {
		if err := p.Sign(ctx, req, provider.Chat, body); err != nil {
			return nil, 502, err
		}
		if drawsCodex(p) {
			// the images API answers in JSON, not the stream Codex's
			// signing asks of its Responses; the id is Codex CLI's own
			req.Header.Set("Accept", "application/json")
			req.Header.Set("x-codex-imagegen-request-id", newUUID())
			req.Header.Set("x-codex-image-turn-id", newUUID())
		}
	} else {
		// Google's API keys go in their own header
		req.Header.Set("x-goog-api-key", p.Key)
		for k, v := range p.SentHeaders(ctx) {
			catalog.PutUserHeader(req.Header, k, v)
		}
	}
	for k, v := range extra {
		req.Header[k] = v
	}
	asked := time.Now()
	res, err := s.sendSide(&p, req) // a plugin's through the plugin
	if err != nil {
		if ctx.Err() != nil {
			return nil, 504, fmt.Errorf("%s didn't answer in %s", p.Name, givenTo(ctx, asked))
		}
		return nil, 502, err
	}
	defer res.Body.Close()
	heardReply(ctx, p, res)
	if drawsCodex(p) {
		// the image window a ChatGPT account's reply tells, a 200's too,
		// for its card and a refusal's rest (#6412)
		heardCodexImage(p, res.Header)
	}
	answered := time.Since(asked)
	rb := &tracked{r: res.Body, last: time.Now()}
	b, err := io.ReadAll(io.LimitReader(rb, 256<<20))
	if err != nil {
		if ctx.Err() != nil {
			// not a bare "context deadline exceeded" (#1576): the vendor
			// began answering, and its answer is what ran out of time
			return nil, 504, fmt.Errorf("%s began answering after %s (%d %s) but hadn't sent all of its answer in %s: %s", p.Name, answered.Round(time.Second), res.StatusCode, http.StatusText(res.StatusCode), givenTo(ctx, asked), stalledAt(b, time.Since(rb.last)))
		}
		return nil, 502, err
	}
	if res.StatusCode >= 300 {
		heardWait(ctx, res.Header)
		hint := ""
		if drawsCodex(p) && res.StatusCode == http.StatusForbidden {
			hint = fmt.Sprintf(" — ChatGPT turned %s's images away: its plan or workspace may not draw, or not with this model (Codex CLI draws with %s)", p.Name, codexDrawer)
		}
		err := fmt.Errorf("%s: %d %s%s%s", provider.HostOf(url), res.StatusCode, http.StatusText(res.StatusCode), errorSaid(b), hint)
		if _, refused := policyRefusal(b); refused {
			err = mediaRefusal{err}
		}
		return b, res.StatusCode, err
	}
	return b, res.StatusCode, nil
}

// tracked is a body that notes when its last bytes came.
type tracked struct {
	r    io.Reader
	last time.Time
}

func (t *tracked) Read(p []byte) (int, error) {
	n, err := t.r.Read(p)
	if n > 0 {
		t.last = time.Now()
	}
	return n, err
}

// stalledAt says where an answer that didn't finish stopped (#1576): how
// much had come, how long nothing more had, and whether the image was
// coming as a link (so the answer itself stuck, after its start) or as
// b64_json (so it was the image's own bytes that came too slowly). A relay
// may answer one size with either, so the two point at different fixes.
func stalledAt(got []byte, quiet time.Duration) string {
	where := fmt.Sprintf("%s had come, and nothing more for the last %s", sizeOf(len(got)), quiet.Round(time.Second))
	switch {
	case bodyHas(got, `"b64_json"`):
		return "it was sending the image itself as b64_json; " + where
	case bodyHas(got, `"url"`):
		return "it was answering with the image's url, not the image; " + where
	}
	return "what came doesn't yet say whether the image was coming as a url or as b64_json; " + where
}

// sizeOf is n bytes for a reader: 386 B, 12.4 KB, 3.0 MB.
func sizeOf(n int) string {
	switch {
	case n < 1000:
		return fmt.Sprintf("%d B", n)
	case n < 1000*1000:
		return fmt.Sprintf("%.1f KB", float64(n)/1000)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/1000/1000)
}

// errorSaid is what an HTTP error's body said, for after its status: the
// vendor's message, a web page by its title, or, for an empty body, that
// it was refused with no details.
func errorSaid(b []byte) string {
	if said, ok := provider.Unsaid(b); ok {
		return ": " + said
	}
	return vendorSaid(provider.VendorMessage(b))
}

// drawImages asks an images API: generations, or edits with the images
// sent along.
func (s *Server) drawImages(ctx context.Context, p provider.Provider, model string, d drawing) (drawn, int, error) {
	if isOpenRouter(p) {
		return s.drawOpenRouterImages(ctx, p, model, d)
	}
	if isModelScope(p) {
		return s.drawModelScope(ctx, p, model, d)
	}
	if arkMedia(p) {
		return s.drawArk(ctx, p, model, d)
	}
	if dashScopeDraws(p, model) {
		return s.drawDashScope(ctx, p, model, d)
	}
	if drawsMiniMax(p, model) {
		return s.drawMiniMax(ctx, p, model, d)
	}
	if p.IsCloudflareAI() {
		return s.drawCloudflare(ctx, p, model, d)
	}
	base := strings.TrimRight(p.Base(provider.Chat), "/")
	if base == "" {
		// a Responses-only relay serves the images API under the same root
		// as its Responses endpoint
		base = strings.TrimRight(p.Base(provider.Responses), "/")
	}
	if drawsCodex(p) || drawsGrok(p) {
		base = strings.TrimRight(p.Base(provider.Responses), "/")
	}
	// the images API's own root, where the user gave one apart from chat
	base = cmp.Or(p.MediaBase(), base)
	var body []byte
	var ct, url string
	m := strings.ToLower(model)
	size := imagesAPISize(p, model, d)
	// the body names the model as the vendor knows it (the
	// id a rename kept); what is chosen above and below reads the
	// model's own id
	sent := provider.UpstreamName(p, model)
	if drawsGrok(p) {
		// Grok's Imagine API takes an aspect ratio, not a size or a quality
		req := grokImagesReq(model, d)
		req["model"] = sent
		if len(d.Images) > 0 {
			var imgs []map[string]string
			for _, pic := range d.Images {
				imgs = append(imgs, map[string]string{"url": pic.dataURL(), "type": "image_url"})
			}
			req["images"] = imgs
			ct, url = "application/json", base+"/images/edits"
		} else {
			ct, url = "application/json", base+"/images/generations"
		}
		body, _ = json.Marshal(req)
	} else if len(d.Images) == 0 {
		req := map[string]any{"model": sent, "prompt": d.Prompt, "n": d.N}
		fields := map[string]string{"size": size, "quality": d.Quality, "background": d.Background, "output_format": d.Format}
		if drawsCopilot(p) {
			// Copilot CLI sends model, prompt, size and quality
			fields = map[string]string{"size": size, "quality": d.Quality}
		} else if !drawsCodex(p) {
			fields["complexity"] = d.Complexity
		}
		if p.IsRemoteMagpie() {
			// the other magpie sends it on in its vendor's own field
			fields["resolution"] = d.Tier
		}
		for k, v := range fields {
			if v != "" {
				req[k] = v
			}
		}
		// only dall-e gives a URL unless asked; gpt-image turns the field away
		if strings.Contains(m, "dall-e") || senseNovaDrawer(m) {
			req["response_format"] = imagesFormat(d.Want)
		}
		maps.Copy(req, d.imageOptions(&p, m))
		body, _ = json.Marshal(req)
		ct, url = "application/json", base+"/images/generations"
	} else if drawsCodex(p) || senseNovaDrawer(m) {
		// ChatGPT's backend takes an edit only as JSON, each image a data URL;
		// so does SenseNova's for its U1 models, which answer in a URL unless
		// asked for base64
		req := map[string]any{"model": sent, "prompt": d.Prompt, "n": d.N}
		if senseNovaDrawer(m) {
			req["response_format"] = imagesFormat(d.Want)
		}
		maps.Copy(req, d.imageOptions(&p, m))
		for k, v := range map[string]string{"size": size, "quality": d.Quality, "background": d.Background, "output_format": d.Format} {
			if v != "" {
				req[k] = v
			}
		}
		var imgs []map[string]string
		for _, pic := range d.Images {
			imgs = append(imgs, map[string]string{"image_url": pic.dataURL()})
		}
		req["images"] = imgs
		if d.Mask != nil {
			req["mask"] = map[string]string{"image_url": d.Mask.dataURL()}
		}
		if d.Markup != nil {
			req["markup"] = map[string]string{"image_url": d.Markup.dataURL()}
		}
		body, _ = json.Marshal(req)
		ct, url = "application/json", base+"/images/edits"
	} else {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		for k, v := range map[string]string{"model": sent, "prompt": d.Prompt, "n": strconv.Itoa(d.N), "size": size, "quality": d.Quality, "complexity": d.Complexity, "background": d.Background, "output_format": d.Format} {
			if v != "" {
				mw.WriteField(k, v)
			}
		}
		for k, v := range d.imageOptions(&p, m) {
			mw.WriteField(k, fieldText(v))
		}
		if strings.Contains(m, "dall-e") {
			mw.WriteField("response_format", imagesFormat(d.Want))
		}
		if p.IsRemoteMagpie() && d.Tier != "" {
			mw.WriteField("resolution", d.Tier)
		}
		field := "image"
		if len(d.Images) > 1 {
			field = "image[]"
		}
		pics := append([]picture(nil), d.Images...)
		fields := make([]string, len(pics))
		for i := range pics {
			fields[i] = field
		}
		if d.Mask != nil {
			pics, fields = append(pics, *d.Mask), append(fields, "mask")
		}
		if d.Markup != nil {
			pics, fields = append(pics, *d.Markup), append(fields, "markup")
		}
		for i, pic := range pics {
			if pic.URL != "" {
				b, mt, err := s.fetchPicture(ctx, pic.URL)
				if err != nil {
					return drawn{}, 400, err
				}
				pic = picture{Mime: mt, Data: b}
			}
			h := textproto.MIMEHeader{}
			h.Set("Content-Disposition", fmt.Sprintf(`form-data; name=%q; filename="image%d%s"`, fields[i], i, extOf(pic.Mime)))
			h.Set("Content-Type", pic.Mime)
			part, _ := mw.CreatePart(h)
			part.Write(pic.Data)
		}
		mw.Close()
		body, ct, url = buf.Bytes(), mw.FormDataContentType(), base+"/images/edits"
	}
	b, code, err := s.send(ctx, p, url, ct, body, true)
	if err != nil {
		return drawn{}, code, err
	}
	return readImagesAnswer(p, url, b, code)
}

// senseNovaDrawer is whether model is one of SenseNova's U1 image models
// (sensenova-u1.5-lite, sensenova-u1.5-fast), whose /images/edits takes
// JSON alone, the images as [{"image_url": "data:…"}], and whose answer
// is a link for 24 hours unless response_format asks for b64_json
// (lileo0668 on Discord).
func senseNovaDrawer(model string) bool {
	return strings.Contains(strings.ToLower(model), "sensenova-u1")
}

// senseNovaOwn are the fields of SenseNova's images API that OpenAI's
// hasn't, which a caller can only send beside OpenAI's: watermark (a
// bool, false for none) and prompt_extend (a bool, true by default), as
// SenseTime's U1.5 Lite Token Plan page documents them (justforlxz on
// X: the watermark switch did nothing).
var senseNovaOwn = []string{"watermark", "prompt_extend"}

// Only send image options from Extra. A multipart form represents every
// option as text, even a zero seed or watermark=false (#11907).
func (d drawing) imageOptions(p *provider.Provider, model string) map[string]any {
	if len(d.Extra) == 0 {
		return nil
	}
	fields := []string{"aspect_ratio", "negative_prompt", "seed", "watermark"}
	if senseNovaDrawer(model) {
		fields = senseNovaOwn
	} else if p.Account != nil {
		return nil
	}
	options := make(map[string]any, len(fields))
	for _, k := range fields {
		v, ok := d.Extra[k]
		if !ok {
			continue
		}
		if d.Form {
			v = formValue(k, v, []string{"negative_prompt", "aspect_ratio"})
		}
		options[k] = v
	}
	return options
}

// imagesFormat is the response_format asked of an images API that answers
// in a link unless asked otherwise (dall-e, SenseNova's U1): url when the
// caller asked for url, which is then answered by that link, else
// b64_json.
func imagesFormat(want string) string {
	if strings.EqualFold(want, "url") {
		return "url"
	}
	return "b64_json"
}

// drawOpenRouterImages asks OpenRouter's dedicated Images API, which accepts
// reference images as input_references rather than OpenAI's edits multipart.
func (s *Server) drawOpenRouterImages(ctx context.Context, p provider.Provider, model string, d drawing) (drawn, int, error) {
	if d.Mask != nil {
		return drawn{}, http.StatusBadRequest, errors.New("OpenRouter's images API does not support mask edits")
	}
	if d.Markup != nil {
		return drawn{}, http.StatusBadRequest, errors.New("OpenRouter's images API does not support a markup layer")
	}
	body, _ := json.Marshal(openRouterImagesReq(model, d))
	body = rewriteModel(body, provider.UpstreamName(p, model))
	url := strings.TrimRight(p.Base(provider.Chat), "/") + "/images"
	b, code, err := s.send(ctx, p, url, "application/json", body, true)
	if err != nil {
		return drawn{}, code, err
	}
	return readImagesAnswer(p, url, b, code)
}

// openRouterImagesReq is d as OpenRouter's Image API takes it.
func openRouterImagesReq(model string, d drawing) map[string]any {
	req := map[string]any{"model": model, "prompt": d.Prompt, "n": d.N}
	for k, v := range map[string]string{"quality": d.Quality, "background": d.Background, "output_format": d.Format} {
		if v != "" {
			req[k] = v
		}
	}
	openRouterSize(req, model, d.shape())
	if d.Tier != "" && takesImageSize(model) {
		// OpenRouter's own field for it (512 to 4K); a model that draws at
		// 1K alone is asked at its own
		req["resolution"] = d.Tier
	}
	if len(d.Images) > 0 {
		refs := make([]map[string]any, 0, len(d.Images))
		for _, pic := range d.Images {
			refs = append(refs, map[string]any{"type": "image_url", "image_url": map[string]string{"url": pic.dataURL()}})
		}
		req["input_references"] = refs
	}
	return req
}

// openRouterSize puts an images API size into req as OpenRouter's Image API
// takes it. Pixels ("1536x1024") go as aspect_ratio, and as resolution
// when they ask for more than 1K: no endpoint of its /images/models lists
// size among what it takes, and Sourceful's Riverflow V2 and xAI's answer
// a pixel size with 400 "does not support explicit pixel sizes. Use
// resolution and aspect_ratio instead." A ratio ("16:9") is an
// aspect_ratio, and a tier ("2K", "auto") goes as the size it is. A
// model that draws at 1K alone (takesImageSize) is sent no resolution.
func openRouterSize(req map[string]any, model, size string) {
	size = strings.TrimSpace(size)
	if size == "" {
		return
	}
	if strings.Contains(size, ":") {
		req["aspect_ratio"] = size
		return
	}
	r := aspectAmong(size, []string{"1:1", "2:3", "3:2", "3:4", "4:3", "9:16", "16:9", "21:9"})
	if r == "" {
		req["size"] = size
		return
	}
	req["aspect_ratio"] = r
	if t := imageSizeOf(size); t != "" && takesImageSize(model) {
		req["resolution"] = t
	}
}

// readImagesAnswer reads an images API's answer to url: its images, as bytes
// or the URLs the vendor keeps them at, and what they cost.
func readImagesAnswer(p provider.Provider, url string, b []byte, code int) (drawn, int, error) {
	var res struct {
		Data []struct {
			B64       string `json:"b64_json"`
			URL       string `json:"url"`
			Revised   string `json:"revised_prompt"`
			MediaType string `json:"media_type"`
		} `json:"data"`
		OutputFormat string `json:"output_format"`
		Usage        struct {
			Input      int `json:"input_tokens"`
			Output     int `json:"output_tokens"`
			Prompt     int `json:"prompt_tokens"`
			Completion int `json:"completion_tokens"`
			// gpt-image's split of its tokens into text and image ones
			InDetails  *drawTokens `json:"input_tokens_details"`
			OutDetails *drawTokens `json:"output_tokens_details"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(b, &res); err != nil {
		return drawn{}, 502, fmt.Errorf("%s's answer isn't an images API's: %v", p.Name, err)
	}
	input, output := res.Usage.Input, res.Usage.Output
	if input == 0 {
		input = res.Usage.Prompt
	}
	if output == 0 {
		output = res.Usage.Completion
	}
	out := drawn{Input: input, Output: output}
	// the tokens by part, as gpt-image's price is given (drawnUse): an
	// answer that counted tokens and didn't split its input counts it as
	// the prompt's text, unless the call was given images to draw from
	if input+output > 0 {
		if d := res.Usage.InDetails; d != nil {
			out.Tokens.Set(catalog.MediaPart("text", "input", ""), float64(d.Text))
			out.Tokens.Set(catalog.MediaPart("image", "input", ""), float64(d.Image))
		} else {
			out.textIn = input
		}
		if d := res.Usage.OutDetails; d != nil {
			out.Tokens.Set(catalog.MediaPart("text", "output", ""), float64(d.Text))
			out.Tokens.Set(catalog.MediaPart("image", "output", ""), float64(d.Image))
		} else {
			out.Tokens.Set(catalog.MediaPart("image", "output", ""), float64(output))
		}
	}
	for _, e := range res.Data {
		if e.Revised != "" {
			out.Revised = e.Revised
		}
		if e.B64 != "" {
			data, err := base64.StdEncoding.DecodeString(e.B64)
			if err != nil {
				return drawn{}, 502, fmt.Errorf("%s's image isn't base64: %v", p.Name, err)
			}
			mime := e.MediaType
			if mime == "" {
				mime = http.DetectContentType(data)
			}
			out.Images = append(out.Images, picture{Mime: mime, Data: data})
		} else if e.URL != "" {
			out.Images = append(out.Images, picture{URL: e.URL})
		}
	}
	if len(out.Images) == 0 {
		// an answer with no image says why, or is shown as it came
		return out, saidStatus(provider.VendorMessage(b)), fmt.Errorf("%s answered with no image%s", provider.HostOf(url), vendorSaid(provider.VendorMessage(b)))
	}
	return out, code, nil
}

// fetchPicture downloads an image an edit was given by URL, for an images
// API that takes only files. The URL is the caller's: it is fetched from
// public addresses only (publicClient), from wherever the request came,
// and what comes must be an image.
func (s *Server) fetchPicture(ctx context.Context, url string) ([]byte, string, error) {
	b, _, err := FetchImage(ctx, publicClient, url)
	if err != nil {
		return nil, "", fmt.Errorf("couldn't fetch the image at %s: %v", url, err)
	}
	mt := http.DetectContentType(b)
	if !strings.HasPrefix(mt, "image/") {
		return nil, "", fmt.Errorf("couldn't use the image at %s: it isn't an image (it reads as %s)", url, mt)
	}
	return b, mt, nil
}

// inline says a response_format asks for the image itself.
func inline(format string) bool { return strings.EqualFold(format, "b64_json") }

// ImageStall is how long an image being downloaded may send nothing before
// the download is given up, and ImageLongest how long it may take in all
// at the least: as long as drawTimeout where Settings gives drawing longer,
// as a vendor slow to draw can be as slow to hand the image over. A slow
// download goes on while it moves: a 4K PNG is 10 MB and more, and a cap
// on the whole of it (generate_image's was 2 minutes) lost one that was
// still coming (#1576).
var (
	ImageStall   = time.Minute
	ImageLongest = 5 * time.Minute
)

// imageLongest is how long a download may take in all: ImageLongest, or
// drawTimeout where that is longer.
func imageLongest() time.Duration { return max(ImageLongest, drawTimeout()) }

// maxImageBytes is the most of an image a download reads.
const maxImageBytes = 64 << 20

var errImageStalled = errors.New("the download stalled")

// FetchImage downloads the image at url with c: its bytes, and its type —
// what the bytes are, over what the server says. It gives up when nothing
// comes for ImageStall or it has taken imageLongest, and says which, and
// how much had come.
func FetchImage(ctx context.Context, c *http.Client, url string) ([]byte, string, error) {
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		return nil, "", fmt.Errorf("%q isn't an http(s) URL", url)
	}
	longest := imageLongest()
	ctx, cancel := context.WithTimeout(ctx, longest)
	defer cancel()
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	stall := time.AfterFunc(ImageStall, func() { stop(errImageStalled) })
	defer stall.Stop()
	got := 0
	why := func(err error) error {
		if ctx.Err() == nil {
			return err
		}
		switch context.Cause(ctx) {
		case errImageStalled:
			return fmt.Errorf("nothing came for %s, after %s", ImageStall, mb(got))
		case context.DeadlineExceeded:
			return fmt.Errorf("only %s came in %s", mb(got), longest)
		}
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, "", err
	}
	res, err := c.Do(req)
	if err != nil {
		return nil, "", why(err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		return nil, "", errors.New(res.Status)
	}
	var buf bytes.Buffer
	chunk := make([]byte, 256<<10)
	for {
		stall.Reset(ImageStall)
		n, err := res.Body.Read(chunk)
		buf.Write(chunk[:n])
		if got = buf.Len(); got > maxImageBytes {
			return nil, "", fmt.Errorf("it is over %s", mb(maxImageBytes))
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, "", why(err)
		}
	}
	b := buf.Bytes()
	mt, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if sniffed := http.DetectContentType(b); strings.HasPrefix(sniffed, "image/") || !strings.HasPrefix(mt, "image/") {
		mt = sniffed
	}
	return b, mt, nil
}

// maxAnswerImages is how many images one answer of a vendor has fetched
// from the URLs in it, and maxAnswerBytes the most they are together: the
// vendor writes the list, and all of them are held at once to be answered
// inline. The images APIs draw 10 a call at most, Seedream's sequences 15.
const maxAnswerImages = 16

var maxAnswerBytes = 256 << 20

// AnswerImages fetches the images one answer names by URL, within
// maxAnswerImages and maxAnswerBytes. One past them is an error, and is
// answered as any that can't be fetched is: by its URL, never dropped.
type AnswerImages struct{ asked, bytes int }

// Fetch is FetchImage for the answer's next image.
func (a *AnswerImages) Fetch(ctx context.Context, c *http.Client, url string) ([]byte, string, error) {
	if a.asked >= maxAnswerImages {
		return nil, "", fmt.Errorf("only %d images of one answer are downloaded", maxAnswerImages)
	}
	if a.bytes >= maxAnswerBytes {
		return nil, "", fmt.Errorf("the answer's images before it are %s already", mb(a.bytes))
	}
	a.asked++
	b, mt, err := FetchImage(ctx, c, url)
	a.bytes += len(b)
	return b, mt, err
}

// mb is n bytes as people read it.
func mb(n int) string { return fmt.Sprintf("%.1f MB", float64(n)/(1<<20)) }

func extOf(mimeType string) string {
	switch mimeType {
	case "image/jpeg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	case "video/mp4":
		// a browser recording
		return ".mp4"
	case "image/svg+xml":
		// Recraft's vector models at OpenRouter
		return ".svg"
	}
	return ".png"
}

// drawPrompt is the prompt with what an images API takes as parameters
// said in words, for a model asked in chat.
func drawPrompt(d drawing) string {
	var b strings.Builder
	b.WriteString(d.Prompt)
	if r := aspectOf(d.shape()); r != "" {
		fmt.Fprintf(&b, "\n\nAspect ratio: %s.", r)
	}
	if d.Background == "transparent" {
		b.WriteString(" Transparent background.")
	}
	return b.String()
}

// drawChat asks a chat model to answer with an image, once for each image
// asked for.
func (s *Server) drawChat(ctx context.Context, p provider.Provider, model string, d drawing) (drawn, int, error) {
	content := []map[string]any{{"type": "text", "text": drawPrompt(d)}}
	for _, pic := range d.Images {
		content = append(content, map[string]any{"type": "image_url", "image_url": map[string]string{"url": pic.dataURL()}})
	}
	req := map[string]any{"model": provider.UpstreamName(p, model), "stream": false, "modalities": []string{"image", "text"},
		"messages": []map[string]any{{"role": "user", "content": content}}}
	if c := chatImageConfig(model, d); c != nil {
		req["image_config"] = c
	}
	body, _ := json.Marshal(req)
	url := strings.TrimRight(p.Base(provider.Chat), "/") + "/chat/completions"
	return s.eachDrawing(ctx, d.N, func(ctx context.Context) (drawn, int, error) {
		b, code, err := s.send(ctx, p, url, "application/json", p.Prepare(body), true)
		if err != nil {
			return drawn{}, code, err
		}
		var res struct {
			Choices []struct {
				Message struct {
					Content json.RawMessage `json:"content"`
					Images  []struct {
						ImageURL struct {
							URL string `json:"url"`
						} `json:"image_url"`
					} `json:"images"`
					// a relay's Gemini: the parts as Gemini gives them
					MultiMod []struct {
						InlineData struct {
							Data     string `json:"data"`
							MimeType string `json:"mime_type"`
						} `json:"inline_data"`
					} `json:"multi_mod_content"`
				} `json:"message"`
			} `json:"choices"`
			Usage struct {
				Prompt     int `json:"prompt_tokens"`
				Completion int `json:"completion_tokens"`
			} `json:"usage"`
		}
		if err := json.Unmarshal(b, &res); err != nil {
			return drawn{}, 502, fmt.Errorf("%s's answer isn't chat completions': %v", p.Name, err)
		}
		out := drawn{Input: res.Usage.Prompt, Output: res.Usage.Completion}
		if len(res.Choices) == 0 {
			return out, code, nil
		}
		msg := res.Choices[0].Message
		var srcs []string
		for _, im := range msg.Images {
			srcs = append(srcs, im.ImageURL.URL)
		}
		for _, part := range msg.MultiMod {
			if in := part.InlineData; in.Data != "" {
				srcs = append(srcs, "data:"+cmp.Or(in.MimeType, "image/png")+";base64,"+in.Data)
			}
		}
		var text string
		if json.Unmarshal(msg.Content, &text) != nil {
			var parts []struct {
				Type     string          `json:"type"`
				Text     string          `json:"text"`
				ImageURL json.RawMessage `json:"image_url"`
			}
			json.Unmarshal(msg.Content, &parts)
			for _, part := range parts {
				text += part.Text
				srcs = append(srcs, imageSources(part.ImageURL)...)
			}
		}
		out.Text = strings.TrimSpace(text)
		// a model that puts the image in its text, as markdown
		if len(srcs) == 0 {
			for _, f := range strings.Split(text, "(data:image/")[1:] {
				if end := strings.IndexByte(f, ')'); end > 0 {
					srcs = append(srcs, "data:image/"+f[:end])
				}
			}
		}
		for _, src := range srcs {
			pic, err := pictureOf(src)
			if err != nil {
				return out, 502, fmt.Errorf("%s's image: %v", p.Name, err)
			}
			out.Images = append(out.Images, pic)
		}
		return out, code, nil
	})
}

// drawGemini asks Gemini at Google on its own API, which answers with
// images where its OpenAI-compatible one doesn't.
func (s *Server) drawGemini(ctx context.Context, p provider.Provider, model string, d drawing) (drawn, int, error) {
	parts := []map[string]any{{"text": drawPrompt(d)}}
	for _, pic := range d.Images {
		if pic.URL != "" {
			b, mt, err := s.fetchPicture(ctx, pic.URL)
			if err != nil {
				return drawn{}, 400, err
			}
			pic = picture{Mime: mt, Data: b}
		}
		parts = append(parts, map[string]any{"inlineData": map[string]string{"mimeType": pic.Mime, "data": base64.StdEncoding.EncodeToString(pic.Data)}})
	}
	cfg := map[string]any{"responseModalities": []string{"TEXT", "IMAGE"}}
	if c := imageConfigOf(model, d.shape(), d.Tier); c != nil {
		cfg["imageConfig"] = c
	}
	body, _ := json.Marshal(map[string]any{"contents": []map[string]any{{"role": "user", "parts": parts}}, "generationConfig": cfg})
	base := strings.TrimSuffix(strings.TrimRight(p.Base(provider.Chat), "/"), "/openai")
	sent := provider.UpstreamName(p, model)
	url := base + "/models/" + provider.GeminiModelPath(sent) + ":generateContent"
	sign := false // AI Studio's key, in x-goog-api-key
	if _, ok := vertexGeminiDrawer(p, model); ok {
		// Vertex AI's project (or express mode's global endpoint), signed
		// as its chat is: a Google token, or the express key in
		// x-goog-api-key (#7263)
		bare := strings.TrimPrefix(strings.TrimPrefix(sent, "google/"), "models/")
		url, sign = p.Base(provider.Gemini)+provider.VertexWholePath(bare), true
	}
	return s.eachDrawing(ctx, d.N, func(ctx context.Context) (drawn, int, error) {
		b, code, err := s.send(ctx, p, url, "application/json", body, sign)
		if err != nil {
			return drawn{}, code, err
		}
		var res struct {
			Candidates []struct {
				Content struct {
					Parts []struct {
						Text       string `json:"text"`
						Thought    bool   `json:"thought"`
						InlineData *struct {
							MimeType string `json:"mimeType"`
							Data     string `json:"data"`
						} `json:"inlineData"`
					} `json:"parts"`
				} `json:"content"`
			} `json:"candidates"`
			Usage struct {
				Prompt     int `json:"promptTokenCount"`
				Candidates int `json:"candidatesTokenCount"`
			} `json:"usageMetadata"`
		}
		if err := json.Unmarshal(b, &res); err != nil {
			return drawn{}, 502, fmt.Errorf("%s's answer isn't Gemini's: %v", p.Name, err)
		}
		out := drawn{Input: res.Usage.Prompt, Output: res.Usage.Candidates}
		for _, c := range res.Candidates {
			for _, part := range c.Content.Parts {
				switch {
				case part.InlineData != nil && !part.Thought:
					data, err := base64.StdEncoding.DecodeString(part.InlineData.Data)
					if err != nil {
						return out, 502, fmt.Errorf("%s's image isn't base64: %v", p.Name, err)
					}
					out.Images = append(out.Images, picture{Mime: part.InlineData.MimeType, Data: data})
				case part.Text != "" && !part.Thought:
					out.Text += part.Text
				}
			}
		}
		out.Text = strings.TrimSpace(out.Text)
		return out, code, nil
	})
}

// pluginDrawsGemini is whether model is one p, a plugin, speaks Gemini's
// generateContent to (its npm @ai-sdk/google) and isn't an Imagen, which
// draws on :predict: such a model draws through the plugin's fetch as a
// Google sign-in's draws, on drawCodeAssist.
func pluginDrawsGemini(p provider.Provider, model string) bool {
	return p.IsPlugin() && !catalog.ImagesAPI(model) && slices.Equal(p.APIs(model), []provider.Protocol{provider.CodeAssist})
}

// drawCodeAssist asks an image model on a Google sign-in to draw, as it is
// asked to chat: on Code Assist, in the account's envelope, which asks for
// images beside text for an image model (buildCodeAssistSent); what it
// draws comes back as the pictures of its reply.
func (s *Server) drawCodeAssist(ctx context.Context, p provider.Provider, model string, d drawing) (drawn, int, error) {
	parts := []Part{{Kind: Text, Text: drawPrompt(d)}}
	for _, pic := range d.Images {
		if pic.URL != "" {
			b, mt, err := s.fetchPicture(ctx, pic.URL)
			if err != nil {
				return drawn{}, 400, err
			}
			pic = picture{Mime: mt, Data: b}
		}
		parts = append(parts, Part{Kind: Image, MediaType: pic.Mime, Data: base64.StdEncoding.EncodeToString(pic.Data)})
	}
	req := &Request{Messages: []Message{{Role: "user", Parts: parts}}, draws: true}
	if c := imageConfigOf(model, d.shape(), d.Tier); c != nil {
		// the size and shape the images API asked, in the field a Gemini
		// client's own imageConfig arrives in, which buildCodeAssistSent
		// puts in generationConfig
		b, _ := json.Marshal(c)
		req.ImageConfig = b
	}
	return s.eachDrawing(ctx, d.N, func(ctx context.Context) (drawn, int, error) {
		// one each: the drawings are asked for at once
		ask := s.askTranslated(p, provider.CodeAssist, model, http.Header{}, http.Header{})
		events, code, msg := ask(ctx, req)
		if events == nil {
			return drawn{}, code, errors.New(msg)
		}
		var out drawn
		var failed string
		for ev := range events {
			switch ev.Kind {
			case KImage:
				data, err := base64.StdEncoding.DecodeString(ev.Text)
				if err != nil {
					failed = fmt.Sprintf("%s's image isn't base64: %v", p.Name, err)
					continue
				}
				out.Images = append(out.Images, picture{Mime: cmp.Or(ev.Name, "image/png"), Data: data})
			case KText:
				out.Text += ev.Text
			case KUsage:
				out.Input += ev.Usage.Input + ev.Usage.CacheRead
				out.Output += ev.Usage.Output
			case KError:
				failed = nameOnce(p, ev.Text)
			}
		}
		out.Text = strings.TrimSpace(out.Text)
		if failed != "" && len(out.Images) == 0 {
			return out, saidStatus(failed), errors.New(failed)
		}
		return out, 200, nil
	})
}

// eachDrawing asks once for each of n images, at once, for a vendor that
// draws one image an answer; what they drew and cost is summed.
func (s *Server) eachDrawing(ctx context.Context, n int, ask func(context.Context) (drawn, int, error)) (drawn, int, error) {
	type result struct {
		out     drawn
		code    int
		err     error
		headers http.Header
	}
	sink, hasSink := ctx.Value(replySinkKey{}).(replySink)
	results := make([]result, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			branch := ctx
			var heard heardHeaders
			if hasSink {
				branch = withReplySink(ctx, sink.id, heard.put)
			}
			o, c, e := ask(branch)
			headers := http.Header{}
			heard.into(headers)
			results[i] = result{o, c, e, headers}
		}()
	}
	wg.Wait()
	var out drawn
	code := 200
	var firstErr error
	var headers, errorHeaders http.Header
	for _, r := range results {
		if headers == nil || len(out.Images) == 0 && len(r.out.Images) > 0 {
			headers = r.headers
		}
		out.Input += r.out.Input
		out.Output += r.out.Output
		out.Images = append(out.Images, r.out.Images...)
		if r.out.Text != "" && out.Text == "" {
			out.Text = r.out.Text
		}
		if r.err != nil && firstErr == nil {
			firstErr, code = r.err, r.code
			errorHeaders = r.headers
		}
	}
	// some images drawn is an answer; none, the first failure
	if len(out.Images) == 0 && firstErr != nil {
		if hasSink {
			sink.put(errorHeaders)
		}
		return out, code, firstErr
	}
	if hasSink {
		sink.put(headers)
	}
	return out, 200, nil
}

// aspectOf is the ratio an images API size ("1536x1024") is, as the models
// that take a ratio name it: the nearest of those they take. "" for none
// or "auto".
func aspectOf(size string) string {
	return aspectAmong(size, []string{"1:1", "2:3", "3:2", "3:4", "4:3", "4:5", "5:4", "9:16", "16:9", "21:9"})
}

// imageSizeOf is the Gemini imageSize bucket an images API size asks for:
// the smallest whose long side covers the size asked, and "" when there is
// nothing to ask. Only 2K and 4K go out: a size at or under the model's 1K
// default is drawn at anyway, and imageSize isn't every image model's
// (Vertex lists 1K, 2K, 4K), so the buckets under 1K aren't asked for what
// the default already gives. A ratio given as one ("16:9") says nothing in
// pixels, and is "" too.
func imageSizeOf(size string) string {
	w, h, ok := strings.Cut(strings.ToLower(strings.TrimSpace(size)), "x")
	if !ok {
		return ""
	}
	x, err1 := strconv.ParseFloat(w, 64)
	y, err2 := strconv.ParseFloat(h, 64)
	if err1 != nil || err2 != nil || x <= 0 || y <= 0 {
		return ""
	}
	switch m := math.Max(x, y); {
	case m > 2048:
		return "4K"
	case m > 1024:
		return "2K"
	}
	return ""
}

// imageConfigOf is the imageConfig an images API size asks a Gemini image
// model to draw at: the ratio the size is nearest, with the imageSize
// beside it when a tier is asked, or the size asks past the model's 1K
// default, and the model takes one (takesImageSize). nil for none.
func imageConfigOf(model, size, tier string) map[string]string {
	c := map[string]string{}
	if r := aspectOf(size); r != "" {
		c["aspectRatio"] = r
	}
	if tier == "" {
		tier = imageSizeOf(size)
	}
	if tier != "" && takesImageSize(model) {
		c["imageSize"] = tier
	}
	if len(c) == 0 {
		return nil
	}
	return c
}

// takesImageSize is whether a model can be asked for an imageSize past 1K.
// A Gemini image model that draws at 1K alone refuses one: Gemini 2.x's
// (Google documents imageSize for the Gemini 3 image models only), and a
// Lite's, which answers 2K with 400 "Image size 2K is not supported for
// this model" (gemini-3.1-flash-lite-image, Nano Banana 2 Lite: Dani
// Ariyanto on Discord). Such a model is sent the ratio alone and draws at
// its own 1K, as it does with no size asked. The id is read as Google
// names it, without models/ or a relay's google/; any other model is
// asked as before.
func takesImageSize(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	if i := strings.LastIndex(m, "/"); i >= 0 {
		m = m[i+1:]
	}
	switch {
	case strings.HasPrefix(m, "gemini-2"):
		return false
	case strings.HasPrefix(m, "gemini-") || strings.HasPrefix(m, "nano-banana"):
		return !strings.Contains(m, "lite")
	}
	return true
}

// grokAspects are the aspect ratios Grok's Imagine API takes.
var grokAspects = []string{"1:1", "16:9", "9:16", "4:3", "3:4", "3:2", "2:3", "2:1", "1:2", "19.5:9", "9:19.5", "20:9", "9:20"}

// aspectAmong is size as the nearest of the aspect ratios in ratios: a
// ratio given as one passes through, WIDTHxHEIGHT is matched to the closest.
func aspectAmong(size string, ratios []string) string {
	w, h, ok := strings.Cut(strings.ToLower(strings.TrimSpace(size)), "x")
	if !ok {
		if strings.Contains(size, ":") {
			return strings.TrimSpace(size)
		}
		return ""
	}
	x, err1 := strconv.ParseFloat(w, 64)
	y, err2 := strconv.ParseFloat(h, 64)
	if err1 != nil || err2 != nil || x <= 0 || y <= 0 {
		return ""
	}
	best, bestD := "", math.Inf(1)
	for _, r := range ratios {
		a, b, _ := strings.Cut(r, ":")
		ra, _ := strconv.ParseFloat(a, 64)
		rb, _ := strconv.ParseFloat(b, 64)
		if d := math.Abs(math.Log(x/y) - math.Log(ra/rb)); d < bestD {
			best, bestD = r, d
		}
	}
	return best
}
