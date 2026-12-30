package gateway

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/provider/providertest"
)

func TestImageGenerationVendorFields(t *testing.T) {
	s, e := easeled(t)
	p, err := provider.Find("art")
	if err != nil {
		t.Fatal(err)
	}
	p.Models = append(p.Models, "art-tool-v3")
	if err := provider.Save(*p); err != nil {
		t.Fatal(err)
	}
	if err := providertest.SetModelKind("art/art-tool-v3", provider.KindImage); err != nil {
		t.Fatal(err)
	}
	const path = "/v1/images/generations"
	const body = `{"model":"art/art-tool-v3","prompt":"a bird","quality":"high","seed":0,"watermark":false,"aspect_ratio":"3:2","negative_prompt":"123","user":"local-user","api_key":"not-an-option"}`
	check := func(typ, body string) {
		t.Helper()
		code, _, raw := postImages(t, s, path, typ, body)
		sent := e.got(path)
		if code != 200 || len(sent) == 0 {
			t.Fatalf("generate: %d %s", code, raw)
		}
		var b map[string]any
		if err := json.Unmarshal([]byte(sent[len(sent)-1]), &b); err != nil {
			t.Fatal(err)
		}
		if b["model"] != "art-tool-v3" || b["quality"] != "high" || b["seed"] != float64(0) || b["watermark"] != false || b["aspect_ratio"] != "3:2" || b["negative_prompt"] != "123" || b["user"] != nil || b["api_key"] != nil {
			t.Errorf("upstream got %v", b)
		}
	}
	check("application/json", body)
	var buf bytes.Buffer
	form := multipart.NewWriter(&buf)
	var fields map[string]any
	if err := json.Unmarshal([]byte(body), &fields); err != nil {
		t.Fatal(err)
	}
	for k, v := range fields {
		if err := form.WriteField(k, fmt.Sprint(v)); err != nil {
			t.Fatal(err)
		}
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	check(form.FormDataContentType(), buf.String())
}

func TestImageEditVendorFields(t *testing.T) {
	s, e := easeled(t)
	const path = "/v1/images/edits"
	img := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
	code, _, raw := postImages(t, s, path, "application/json", `{"model":"art/gpt-image-1","image":"`+img+`","prompt":"a bird","seed":17,"watermark":false,"negative_prompt":"123","user":"local-user"}`)
	sent := e.got(path)
	if code != 200 || len(sent) != 1 {
		t.Fatalf("edit: %d %s", code, raw)
	}
	r := httptest.NewRequest("POST", path, strings.NewReader(sent[0]))
	e.mu.Lock()
	r.Header.Set("Content-Type", e.ct[path])
	e.mu.Unlock()
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		t.Fatal(err)
	}
	defer r.MultipartForm.RemoveAll()
	if r.FormValue("seed") != "17" || r.FormValue("watermark") != "false" || r.FormValue("negative_prompt") != "123" || r.FormValue("user") != "" {
		t.Errorf("upstream got %v", r.MultipartForm.Value)
	}
}
