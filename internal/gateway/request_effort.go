package gateway

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

type effortFields struct {
	ReasoningEffort string          `json:"reasoning_effort"`
	Reasoning       json.RawMessage `json:"reasoning"`
	OutputConfig    json.RawMessage `json:"output_config"`
}

func objectOrNull(raw json.RawMessage) bool {
	return len(raw) == 0 || raw[0] == '{' || string(raw) == "null"
}

func configEffort(config []byte) string {
	s, _ := stringBytes(memberOrNil(config, "effort"))
	return string(s)
}

// Amp on OpenRouter can put the only level in reasoning.effort.
func (v effortFields) chatLevel() (key string, config []byte, level string) {
	if v.ReasoningEffort == "" {
		if e := configEffort(v.Reasoning); e != "" {
			return "reasoning", v.Reasoning, e
		}
		if e := configEffort(v.OutputConfig); e != "" {
			return "output_config", v.OutputConfig, e
		}
	}
	return "reasoning_effort", nil, v.ReasoningEffort
}

func bodyEffort(proto provider.Protocol, body []byte) string {
	if proto == provider.Gemini {
		return geminiBodyEffort(body)
	}
	var v effortFields
	if decodeJSONView(body, &v) != nil {
		return ""
	}
	switch proto {
	case provider.Chat:
		_, _, level := v.chatLevel()
		return level
	case provider.Responses:
		if firstByte(v.Reasoning) != '{' {
			return ""
		}
		if e := effortUpdated(body); e != "" {
			return e
		}
		return configEffort(v.Reasoning)
	case provider.Anthropic:
		return configEffort(v.OutputConfig)
	}
	return ""
}

// withEffort is body at level, where it already asks to think.
func withEffort(proto provider.Protocol, body []byte, level string) []byte {
	if level == "" {
		return body
	}
	switch proto {
	case provider.Anthropic:
		return withAnthropicEffort(body, level, false)
	case provider.Chat, provider.Responses:
		var v effortFields
		if decodeJSONView(body, &v) != nil {
			return body
		}
		e := configEffort(v.Reasoning)
		if proto == provider.Chat {
			_, _, e = v.chatLevel()
		}
		if e == "" || e == "none" {
			return body
		}
		return v.withLevel(proto, body, level, false)
	}
	return body
}

// A fixed member (#189) asks even a title request to think.
func withFixedEffort(proto provider.Protocol, body []byte, level string) []byte {
	if level == "" {
		return body
	}
	switch proto {
	case provider.Anthropic:
		return withAnthropicEffort(body, level, true)
	case provider.Gemini:
		return withGeminiEffort(body, topGet(body, "model").String(), level)
	case provider.Chat, provider.Responses:
		var v effortFields
		if decodeJSONView(body, &v) == nil {
			return v.withLevel(proto, body, level, true)
		}
	}
	return body
}

func withBodyEffort(proto provider.Protocol, body []byte, level string) []byte {
	var v effortFields
	if decodeJSONView(body, &v) != nil {
		return body
	}
	return v.withLevel(proto, body, level, false)
}

func (v effortFields) withLevel(proto provider.Protocol, body []byte, level string, fixed bool) []byte {
	switch proto {
	case provider.Chat:
		key, config, _ := v.chatLevel()
		if config == nil {
			return withTopMembers(body, map[string]any{key: level})
		}
		return spliceValues(body, levelEdits(body, key, config, level, nil))
	case provider.Responses:
		if !objectOrNull(v.Reasoning) || !fixed && firstByte(v.Reasoning) != '{' {
			return body
		}
		last := lastEffortUpdate(body)
		var edits []rawEdit
		if fixed || last == nil {
			edits = levelEdits(body, "reasoning", v.Reasoning, level, nil)
		}
		if last != nil {
			edits = replaceValue(edits, body, last, bytesStr(rawJSON(level)))
		}
		return spliceValues(body, edits)
	case provider.Anthropic:
		if firstByte(v.OutputConfig) == '{' {
			return spliceValues(body, levelEdits(body, "output_config", v.OutputConfig, level, nil))
		}
	}
	return body
}

// Responses Lite requires the client's reasoning.context alongside the
// chosen level (#534). The rest of the config stays byte for byte.
func levelEdits(body []byte, key string, config []byte, level string, fields map[string]any) []rawEdit {
	if firstByte(config) != '{' {
		if fields == nil {
			fields = make(map[string]any)
		}
		fields[key] = map[string]string{"effort": level}
		return topEdits(body, fields)
	}
	edits := nestedEdits(body, config, map[string]any{"effort": level})
	if len(fields) > 0 {
		edits = append(edits, topEdits(body, fields)...)
	}
	return edits
}

func withAnthropicEffort(body []byte, level string, fixed bool) []byte {
	var v struct {
		Thinking     json.RawMessage `json:"thinking"`
		OutputConfig json.RawMessage `json:"output_config"`
		MaxTokens    int             `json:"max_tokens"`
	}
	if decodeJSONView(body, &v) != nil || !objectOrNull(v.Thinking) || !objectOrNull(v.OutputConfig) {
		return body
	}
	if fixed {
		if level == "none" {
			return withTopMembers(body, map[string]any{"thinking": map[string]string{"type": "disabled"}})
		}
		level = effortOf(level)
	}
	kind := memberOrNil(v.Thinking, "type")
	adaptive := jsonStringIs(kind, "adaptive")
	enabled := jsonStringIs(kind, "enabled")
	if !fixed && !adaptive && !enabled {
		return body
	}
	var edits []rawEdit
	fields := map[string]any{}
	old := memberOrNil(v.OutputConfig, "effort")
	nameLevel := adaptive || old != nil && string(old) != "null"
	if !adaptive {
		// The budget must leave room for the answer.
		budget := budgetOf(level)
		if v.MaxTokens > 0 {
			budget = min(budget, v.MaxTokens-1)
		}
		switch {
		case budget >= 1024:
			if enabled {
				edits = nestedEdits(body, v.Thinking, map[string]any{"budget_tokens": budget})
			} else {
				fields["thinking"] = map[string]any{"type": "enabled", "budget_tokens": budget}
			}
			nameLevel = nameLevel || levelBeside(body, level, budget)
		case enabled:
			return body
		default:
			nameLevel = nameLevel || claudeTakesEffort(topGet(body, "model").String())
		}
	}
	if nameLevel {
		edits = append(edits, levelEdits(body, "output_config", v.OutputConfig, level, fields)...)
	} else if len(fields) > 0 {
		edits = append(edits, topEdits(body, fields)...)
	}
	// Claude Code can also name a level on a system turn (#7389).
	if level != "" && (bodyHas(body, `"output_config"`) || mayEscapeASCII(body)) {
		messages, _, _ := topMember(body, "messages")
		want := bytesStr(rawJSON(level))
		eachElement(messages, func(item []byte) bool {
			if old := memberOrNil(memberOrNil(item, "output_config"), "effort"); old != nil {
				edits = replaceValue(edits, body, old, want)
			}
			return true
		})
	}
	return spliceValues(body, edits)
}

// max and xhigh share a budget. max_tokens can also lower a budget
// enough for it to read as another level (#7389). Pre-adaptive Claude
// takes only a budget.
func levelBeside(body []byte, level string, budget int) bool {
	if effortOfBudget(budget) == level {
		return false
	}
	model := topGet(body, "model").String()
	_, _, claude := claudeVersionOf(model)
	return !claude || adaptiveOnly(model)
}

// requestEffort is the reasoning a request asks its model for, in its own
// API's words: reasoning_effort, reasoning.effort, or — for Anthropic, when
// it asks to think — output_config's effort or thinking's budget as the
// level it is nearest. "" when it asks for none.
func requestEffort(proto provider.Protocol, body []byte) string {
	if proto != provider.Anthropic {
		return bodyEffort(proto, body)
	}
	var v struct {
		Thinking *struct {
			Type   string `json:"type"`
			Budget int    `json:"budget_tokens"`
		} `json:"thinking"`
		OutputConfig struct {
			Effort string `json:"effort"`
		} `json:"output_config"`
	}
	if decodeJSON(body, &v) != nil || v.Thinking == nil || v.Thinking.Type != "enabled" && v.Thinking.Type != "adaptive" {
		return ""
	}
	if e := effortOf(v.OutputConfig.Effort); e != "" {
		return e
	}
	if e := turnEffort(body); e != "" {
		return e
	}
	return effortOfBudget(v.Thinking.Budget)
}

// withModelEffort is withFixedEffort for a request going to model: a
// Gemini request's thinkingConfig is the one model takes (withGeminiEffortFor),
// using efforts when the provider declares them before the static catalog.
func withModelEffort(proto provider.Protocol, body []byte, model, effort string, efforts []string) []byte {
	if proto == provider.Gemini && effort != "" {
		return withGeminiEffortFor(body, model, effort, efforts)
	}
	return withFixedEffort(proto, body, effort)
}

// withGeminiEffort asks a Gemini request's generationConfig.thinkingConfig
// for effort, as model takes it, keeping includeThoughts as asked: a
// Gemini 2.5 a budget in its range (vertexBudgets; it turns a level away),
// a Gemini 3 a level of low..high (none takes xhigh or max, and it can't
// stop thinking, so none is low; above high only where the model or catalog
// lists it, Gemini 4 Hydrogen's xhigh), a Gemini before 2.5 nothing, as it
// doesn't think. Another model (agy asking an OpenAI one on Gemini's API)
// is asked the level itself, which the translation reads, and none as a
// budget of 0. Antigravity CLI's own request sends thinkingBudget -1, or
// an upper-case level with --effort, which agy allows only per session.
func withGeminiEffort(body []byte, model, effort string) []byte {
	return withGeminiEffortFor(body, model, effort, nil)
}

func withGeminiEffortFor(body []byte, model, effort string, efforts []string) []byte {
	if effort == "" {
		return body
	}
	m := strings.ToLower(strings.TrimPrefix(model, "models/"))
	if i := strings.LastIndex(m, "/"); i >= 0 {
		m = m[i+1:]
	}
	if strings.HasPrefix(m, "gemini-1") || strings.HasPrefix(m, "gemini-2.0") {
		return body
	}
	gcKey, tcKey := "generationConfig", "thinkingConfig"
	raw, found, ok := topMember(body, gcKey)
	if !ok {
		return body
	}
	if !found {
		if snake, has, _ := topMember(body, "generation_config"); has {
			gcKey, raw = "generation_config", snake
		}
	}
	var gc map[string]json.RawMessage
	if firstByte(raw) == '{' {
		if decodePart(raw, &gc, shareRaw) != nil {
			return body
		}
	} else {
		gc = map[string]json.RawMessage{}
	}
	if _, ok := gc[tcKey]; !ok && gc["thinking_config"] != nil {
		tcKey = "thinking_config"
	}
	old := gc[tcKey]
	include := memberOrNil(old, "includeThoughts")
	if include == nil || string(include) == "null" {
		include = memberOrNil(old, "include_thoughts")
	}
	tc := map[string]any{}
	if include != nil && string(include) != "null" {
		tc["includeThoughts"] = json.RawMessage(include)
	}
	// the level as fitted to the model's own (a Gemini 3 Flash takes
	// minimal), in effortRank's words
	level := strings.ToLower(strings.TrimSpace(effort))
	if l := effortOf(level); l != "" && level != "none" && level != "minimal" {
		level = l
	}
	switch off, least, most, ok := vertexBudgets(m); {
	case ok && level == "none":
		// asked to think no more than it can help: thoughts aren't asked
		// for where thinking is off ("include_thoughts is only enabled
		// when thinking is enabled")
		tc = map[string]any{"thinkingBudget": off}
	case ok:
		tc["thinkingBudget"] = min(max(budgetOf(effortOf(level)), least), most)
	case strings.HasPrefix(m, "gemini-"):
		switch at := slices.Index(effortRank, level); {
		case level == "none" || at >= 0 && at < slices.Index(effortRank, "low"):
			if level != "minimal" {
				level = "low"
			}
		case at > slices.Index(effortRank, "high"):
			// above high only where the provider or catalog lists such a
			// level: Gemini 4 Hydrogen takes xhigh, every Gemini before it
			// high at most
			fit := "high"
			ls := efforts
			if len(ls) == 0 {
				ls = catalog.EffortsOf(m)
			}
			if len(ls) > 0 {
				if l := catalog.NearestEffort(level, ls); slices.Index(effortRank, l) > slices.Index(effortRank, "high") {
					fit = l
				}
			}
			level = fit
		}
		tc["thinkingLevel"] = level
	case level == "none":
		tc = map[string]any{"thinkingBudget": 0}
	default:
		tc["thinkingLevel"] = level
	}
	gc[tcKey] = rawJSON(tc)
	return withTopMembers(body, map[string]any{gcKey: gc})
}
