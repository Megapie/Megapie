package gateway

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/provider"
)

func TestToolSchemaKeywordsStayOutOfExamples(t *testing.T) {
	const tool = `{"name":"convert","parameters":{"type":"array","items":[{"type":"string"}],"additionalItems":{"type":"object","properties":{"oneOf":{"type":["string","null"],"pattern":"a\\0b"},"option":{"oneOf":[{"enum":[1,2]},{"const":true}]}}},"examples":[{"type":["string","null"],"pattern":"a\\0b","oneOf":[{"enum":[1,2]}]}]}}`
	body := []byte(` {"model":"gemini-3-pro","tools":[` + tool + `],"input":"do not change any text"} `)
	for _, test := range []struct {
		name       string
		fn         func([]byte) []byte
		path, want string
	}{
		{"gemini", func(b []byte) []byte { return geminiTypes(modelOf(b), b, false) }, "oneOf.nullable", "true"},
		{"patterns", func(b []byte) []byte { return toolPatterns(b, unicodeNullEscape) }, "oneOf.pattern", `a\u0000b`},
		{"kimi", func(b []byte) []byte {
			return kimiToolTypes(provider.Provider{Responses: "https://api.moonshot.ai/v1"}, provider.Responses, b)
		}, "option.oneOf.0.type", "integer"},
		{"oneOf", func(b []byte) []byte {
			return toolOneOfAsAnyOf(provider.Provider{Responses: "https://openrouter.ai/v1"}, provider.Responses, b)
		}, "option.anyOf.1.const", "true"},
	} {
		t.Run(test.name, func(t *testing.T) {
			in := bytes.Clone(body)
			got := test.fn(in)
			const root = "tools.0.parameters."
			if !json.Valid(got) || gjson.GetBytes(got, root+"additionalItems.properties."+test.path).String() != test.want {
				t.Fatalf("nested schema %s: %s", test.path, got)
			}
			if gjson.GetBytes(got, root+"examples").Raw != gjson.GetBytes(body, root+"examples").Raw || !bytes.Equal(body, in) {
				t.Errorf("rewrote example or original: %s", got)
			}
		})
	}
}

func TestToolSchemaRequiredKeepsClientData(t *testing.T) {
	const schema = `{ "type":["object","null"],"patternProperties":{"a":{"required":null,"type":"string"}}, "contentSchema":{"type":"object"}, "examples":[{ "nonce":9007199254740993, "required":null, "type":"object" }], "properties":{"child":{"type":"object","required":null},"x":{"type":"string","required":null},"name":{"type":"string","default":"<x>"}} }`
	check := func(t *testing.T, got []byte) {
		t.Helper()
		if !json.Valid(got) {
			t.Fatalf("schema: %s", got)
		}
		for _, p := range []string{"required", "contentSchema.required", "properties.child.required"} {
			if gjson.GetBytes(got, p).Raw != "[]" {
				t.Errorf("missing %s: %s", p, got)
			}
		}
		for _, p := range []string{"patternProperties.a.required", "properties.x.required"} {
			if gjson.GetBytes(got, p).Exists() {
				t.Errorf("retained %s: %s", p, got)
			}
		}
		if gjson.GetBytes(got, "examples").Raw != gjson.Get(schema, "examples").Raw || gjson.GetBytes(got, "properties.name").Raw != gjson.Get(schema, "properties.name").Raw {
			t.Errorf("rewrote example or unrelated field: %s", got)
		}
	}
	t.Run("translated", func(t *testing.T) {
		got, changed := requiredFilledSchema([]byte(" " + schema + " "))
		if !changed {
			t.Fatal("no schema change")
		}
		check(t, got)
		if _, again := requiredFilledSchema(got); again {
			t.Error("changed twice")
		}
	})
	for _, path := range []string{"parameters", "input_schema", "function.parameters"} {
		t.Run(path, func(t *testing.T) {
			tool := `{"name":"test","` + path + `":` + schema + `}`
			if path == "function.parameters" {
				tool = `{"type":"function","function":{"name":"test","parameters":` + schema + `}}`
			}
			body := []byte(` {"tools":[` + tool + `],"input":"go"} `)
			in := bytes.Clone(body)
			got := toolsRequiredFilled(in)
			check(t, []byte(gjson.GetBytes(got, "tools.0."+path).Raw))
			if !bytes.Equal(body, in) || !bytes.Equal(got, toolsRequiredFilled(got)) {
				t.Error("mutated input or changed twice")
			}
		})
	}
}

func TestToolSchemaSharedReferencesAndConditions(t *testing.T) {
	const schema = `{"properties":{"a":{"$ref":"#/$defs/c"},"b":{"$ref":"#/$defs/c"},"item":{"if":{"const":true},"not":{"enum":[2,3]},"then":{"enum":[4,5]}}},"$defs":{"c":{"description":"x"}}}`
	body := []byte(` {"model":"gemini-3-pro","tools":[{"name":"x","input_schema":` + schema + `}]} `)
	got := kimiToolTypes(provider.Provider{Responses: "https://api.moonshot.ai/v1"}, provider.Responses, body)
	if !json.Valid(got) || bytes.Count(got, []byte(`"type":`)) != 4 ||
		!gjson.GetBytes(got, `tools.0.input_schema.$defs.c.type`).Exists() ||
		gjson.GetBytes(got, "tools.0.input_schema.properties.item.if.type").String() != "boolean" ||
		gjson.GetBytes(got, "tools.0.input_schema.properties.item.not.type").String() != "integer" ||
		gjson.GetBytes(got, "tools.0.input_schema.properties.item.then.type").String() != "integer" {
		t.Errorf("reference target: %s", got)
	}
	gem := geminiTypes(modelOf(body), body, false)
	const item = "tools.0.input_schema.properties.item."
	for _, k := range []string{"if", "not"} {
		if gjson.GetBytes(gem, item+k).Raw != gjson.GetBytes(body, item+k).Raw {
			t.Errorf("changed %s: %s", k, gem)
		}
	}
	if gjson.GetBytes(gem, item+"then.type").String() != "integer" {
		t.Errorf("missed then: %s", gem)
	}
}

func TestToolSchemaAdditionalPropertiesKeepsBooleanLimits(t *testing.T) {
	for _, tc := range []struct{ name, tool, root string }{
		{"chat", `{"function":{"name":"x","parameters":%s}}`, "function.parameters"},
		{"responses", `{"name":"x","parameters":%s}`, "parameters"},
		{"messages", `{"name":"x","input_schema":%s}`, "input_schema"},
	} {
		for _, keep := range []bool{false, true} {
			for _, leaf := range []string{`{"x-annotation":true,"type":"string"}`, `{"if":{"enum":["x"]},"then":{"items":true},"else":{"x-annotation":1}}`} {
				schema := `{"type":"object","properties":{"closed":{"type":"object","additionalProperties":false}},"additionalProperties":` + leaf + `,"unevaluatedProperties":false}`
				body := []byte(`{"model":"gemini-3-pro","tools":[` + strings.Replace(tc.tool, "%s", schema, 1) + `]}`)
				got := geminiTypes(modelOf(body), body, keep)
				root := gjson.GetBytes(got, "tools.0."+tc.root)
				if !json.Valid(got) || strings.Contains(root.Raw, "x-annotation") || root.Get("properties.closed.additionalProperties").Raw != "false" || root.Get("unevaluatedProperties").Raw != "false" {
					t.Errorf("%s keepUnions=%v: %s", tc.name, keep, got)
				}
				if strings.Contains(leaf, "then") && root.Get("additionalProperties.then.items.type").String() != "string" {
					t.Errorf("nested boolean: %s", got)
				}
			}
		}
	}
}

func BenchmarkToolSchema(b *testing.B) {
	tool := `{"type":"function","function":{"name":"open","parameters":{"type":"object","properties":{"path":{"pattern":"a\\0b","type":["string","null"]},"value":{"oneOf":[{"enum":[1,2]},{"const":true}]}}}}}`
	body := []byte(`{"model":"gemini-3-pro","tools":[` + strings.Repeat(tool+",", 63) + tool + `],"messages":[{"role":"user","content":"` + strings.Repeat("history", 50000) + `"}]}`)
	for _, tc := range []struct {
		name string
		fn   func([]byte) []byte
	}{
		{"required", toolsRequiredFilled},
		{"gemini", func(b []byte) []byte { return geminiTypes(modelOf(b), b, false) }},
		{"patterns", func(b []byte) []byte { return toolPatterns(b, unicodeNullEscape) }},
		{"kimi", func(b []byte) []byte {
			return kimiToolTypes(provider.Provider{Chat: "https://api.moonshot.ai/v1"}, provider.Chat, b)
		}},
		{"oneOf", func(b []byte) []byte {
			return toolOneOfAsAnyOf(provider.Provider{Chat: "https://openrouter.ai/v1"}, provider.Chat, b)
		}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			if bytes.Equal(tc.fn(body), body) {
				b.Fatal("no schema change")
			}
			b.ReportAllocs()
			for b.Loop() {
				tc.fn(body)
			}
		})
	}
}

func TestToolSchemaReferenceNames(t *testing.T) {
	const schema = `{"type":"object","properties":{"input":{"$ref":"#/$defs/file%7E1name"}},"$defs":{"file/name":{"pattern":"^[a-z]"},"file~1name":{"minimum":2}}}`
	if got := geminiParameterTypes([]byte(schema), false); gjson.GetBytes(got, "properties.input.type").String() != "string" {
		t.Errorf("Gemini assigned the type of the wrong definition: %s", got)
	}
	q := []byte(`{"tools":[{"name":"read","parameters":` + schema + `}]}`)
	sent := kimiToolTypes(provider.Provider{Chat: "https://api.moonshot.ai/v1"}, provider.Chat, q)
	defs := gjson.GetBytes(sent, `tools.0.parameters.$defs`)
	if defs.Get("file/name.type").String() != "string" || defs.Get("file~1name.type").Exists() {
		t.Errorf("Kimi typed the wrong definition: %s", sent)
	}
}

func TestToolSchemaReferenceChainAndCycle(t *testing.T) {
	var s strings.Builder
	s.WriteString(`{"type":"object","properties":{"item":{"$ref":"#/$defs/d20"},"cycle":{"$ref":"#/$defs/loop"}},"$defs":{"d0":{"type":"string"},"loop":{"$ref":"#/$defs/loop"}`)
	for i := 1; i <= 20; i++ {
		fmt.Fprintf(&s, `,"d%d":{"$ref":"#/$defs/d%d"}`, i, i-1)
	}
	s.WriteString("}}")
	got := geminiParameterTypes([]byte(s.String()), false)
	if gjson.GetBytes(got, "properties.item.type").String() != "string" || gjson.GetBytes(got, "properties.cycle.type").Exists() {
		t.Errorf("finite reference lost its type or recursive reference guessed one: %s", gjson.GetBytes(got, "properties"))
	}
}

func TestKimiEnumOnReferenceKeepsTheTypeOnItsTarget(t *testing.T) {
	body := []byte(`{"tools":[{"name":"choose","parameters":{"type":"object","properties":{"mode":{"$ref":"#/$defs/mode","enum":["a","b"]}},"$defs":{"mode":{"enum":["a","b","c"]}}}}]}`)
	p := provider.Provider{Chat: "https://api.moonshot.ai/v1"}
	sent := kimiToolTypes(p, provider.Chat, body)
	params := gjson.GetBytes(sent, "tools.0.parameters")
	if params.Get("properties.mode.type").Exists() || params.Get("$defs.mode.type").String() != "string" || params.Get("properties.mode.enum").Raw != `["a","b"]` {
		t.Fatalf("Kimi refuses a type beside a reference: %s", params)
	}
}

func BenchmarkSchemaReferences(b *testing.B) {
	automation, err := os.ReadFile("../provider/testdata/codex_automation_update_schema.json")
	if err != nil {
		b.Fatal(err)
	}
	var shared strings.Builder
	shared.WriteString(`{"type":"object","properties":{`)
	for i := range 32 {
		if i > 0 {
			shared.WriteByte(',')
		}
		fmt.Fprintf(&shared, `"input%02d":{"$ref":"#/$defs/format"}`, i)
	}
	shared.WriteString(`},"$defs":{"format":{"oneOf":[{"$ref":"#/$defs/basic"},{"$ref":"#/$defs/zip"}]},"zip":{"allOf":[{"$ref":"#/$defs/basic"},{"pattern":"zip"}]},"basic":{"type":"string"}}}`)
	for _, tc := range []struct {
		name   string
		schema []byte
	}{{"automation", automation}, {"shared", []byte(shared.String())}} {
		body := []byte(`{"tools":[{"name":"call","parameters":` + string(tc.schema) + `}]}`)
		b.Run("gemini/"+tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				geminiParameterTypes(tc.schema, false)
			}
		})
		b.Run("kimi/"+tc.name, func(b *testing.B) {
			p := provider.Provider{Responses: "https://api.moonshot.ai/v1"}
			b.ReportAllocs()
			for b.Loop() {
				kimiToolTypes(p, provider.Responses, body)
			}
		})
	}
}

func TestToolSchemaRecursiveAliasesKeepTheirOwnConstraints(t *testing.T) {
	// A is a string through allOf. Its alias B must get the same type
	// whether or not the walk has already gone through A to reach it.
	for _, first := range []string{"a", "b"} {
		schema := fmt.Sprintf(`{"type":"object","properties":{"first":{"$ref":"#/$defs/%s"},"alias":{"$ref":"#/$defs/b"},"source":{"$ref":"#/$defs/a"}},"$defs":{"a":{"allOf":[{"$ref":"#/$defs/b"},{"type":"string"}]},"b":{"$ref":"#/$defs/a"}}}`, first)
		props := gjson.GetBytes(geminiParameterTypes([]byte(schema), false), "properties")
		for _, key := range []string{"first", "alias", "source"} {
			if props.Get(key+".type").String() != "string" {
				t.Errorf("visiting %s first changed the type of %s: %s", first, key, props)
			}
		}
	}
}

func BenchmarkKimiMixedSchema(b *testing.B) {
	const tool = `{"type":"function","name":"read","parameters":{"type":"object","properties":{"encoding":{"enum":["binary","utf8"]},"value":{"$ref":"#/$defs/value"}},"$defs":{"value":{"oneOf":[{"type":"integer"},{"type":"string"}]}}}}`
	body := []byte(`{"model":"m","tools":[` + strings.Repeat(tool+",", 31) + tool + `],"input":"` + strings.Repeat("history", 50000) + `"}`)
	p := provider.Provider{Responses: "https://api.moonshot.ai/v1"}
	b.ReportAllocs()
	for b.Loop() {
		kimiToolTypes(p, provider.Responses, body)
	}
}

func TestKimiReferenceUsesItsElementsDeclaredTypes(t *testing.T) {
	const input = `{"tools":[{"name":"read","parameters":{"type":"object","properties":{"arg":{"$ref":"#/$defs/arg"},"second":{"$ref":"#/%24defs/arg"}},"$defs":{"arg":{"oneOf":[{"enum":["one","two"],"items":{"type":"string"}},{"type":"string"}]}}}}]}`
	body := kimiToolTypes(provider.Provider{Responses: "https://api.moonshot.ai/v1"}, provider.Responses, []byte(input))
	arg := gjson.GetBytes(body, "tools.0.parameters.$defs.arg")
	if !json.Valid(body) || arg.Get("type").Raw != `["string","array"]` || arg.Get("oneOf.0.type").String() != "array" || bytes.Count([]byte(arg.Raw), []byte(`"type":`)) != 4 {
		t.Errorf("declared types disagree with the referenced union: %s", arg.Raw)
	}
}
