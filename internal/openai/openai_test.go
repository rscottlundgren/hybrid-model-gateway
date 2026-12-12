package openai

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func decode(t *testing.T, body string) ChatRequest {
	t.Helper()
	var r ChatRequest
	if err := json.Unmarshal([]byte(body), &r); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return r
}

func TestContentAsStringOrParts(t *testing.T) {
	r := decode(t, `{"model":"hmg-bedrock","messages":[
		{"role":"system","content":"Be brief."},
		{"role":"user","content":[{"type":"text","text":"Hello, "},{"type":"text","text":"world"}]},
		{"role":"assistant","content":null}
	]}`)
	want := []Content{"Be brief.", "Hello, world", ""}
	for i, w := range want {
		if r.Messages[i].Content != w {
			t.Errorf("messages[%d].content = %q, want %q", i, r.Messages[i].Content, w)
		}
	}
	if err := r.Validate(); err != nil {
		t.Errorf("Validate: %v", err)
	}
}

func TestNonTextPartIsRejected(t *testing.T) {
	var r ChatRequest
	err := json.Unmarshal([]byte(`{"model":"m","messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"x"}}]}]}`), &r)
	if err == nil || !strings.Contains(err.Error(), "image_url") {
		t.Errorf("err = %v, want one naming the image_url part", err)
	}
}

func TestStopAsStringOrList(t *testing.T) {
	if r := decode(t, `{"stop":"\n\n"}`); len(r.Stop) != 1 || r.Stop[0] != "\n\n" {
		t.Errorf("stop string: got %q", r.Stop)
	}
	if r := decode(t, `{"stop":["a","b"]}`); len(r.Stop) != 2 {
		t.Errorf("stop list: got %q", r.Stop)
	}
}

func TestValidate(t *testing.T) {
	cases := map[string]struct {
		body string
		want string // substring of the error; "" means valid
	}{
		"valid":          {`{"model":"m","messages":[{"role":"user","content":"hi"}]}`, ""},
		"developer role": {`{"model":"m","messages":[{"role":"developer","content":"x"},{"role":"user","content":"hi"}]}`, ""},
		"tools: null":    {`{"model":"m","messages":[{"role":"user","content":"hi"}],"tools":null}`, ""},
		"no model":       {`{"messages":[{"role":"user","content":"hi"}]}`, "model is required"},
		"no messages":    {`{"model":"m","messages":[]}`, "messages must not be empty"},
		"tool role":      {`{"model":"m","messages":[{"role":"tool","content":"x"}]}`, `role "tool"`},
		"tools offered":  {`{"model":"m","messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function"}]}`, ""},
		"tools, auto":    {`{"model":"m","messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function"}],"tool_choice":"auto"}`, ""},
		"tools, none":    {`{"model":"m","messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function"}],"tool_choice":"none"}`, ""},
		"tool required":  {`{"model":"m","messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function"}],"tool_choice":"required"}`, "tool calling"},
		"tool named":     {`{"model":"m","messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function"}],"tool_choice":{"type":"function","function":{"name":"f"}}}`, "tool calling"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			r := decode(t, c.body)
			err := r.Validate()
			switch {
			case c.want == "" && err != nil:
				t.Errorf("want valid, got %v", err)
			case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
				t.Errorf("err = %v, want it to contain %q", err, c.want)
			}
		})
	}
}

func TestMaxOutputTokensPrefersNewerField(t *testing.T) {
	r := decode(t, `{"max_tokens":100,"max_completion_tokens":200}`)
	if got := r.MaxOutputTokens(); got == nil || *got != 200 {
		t.Errorf("MaxOutputTokens = %v, want 200", got)
	}
	r = decode(t, `{"max_tokens":100}`)
	if got := r.MaxOutputTokens(); got == nil || *got != 100 {
		t.Errorf("MaxOutputTokens = %v, want 100", got)
	}
	r = decode(t, `{}`)
	if got := r.MaxOutputTokens(); got != nil {
		t.Errorf("MaxOutputTokens = %v, want nil", *got)
	}
}

func TestWriteErrorShape(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteError(rec, 400, ErrInvalidRequest, "model is required")

	if rec.Code != 400 {
		t.Errorf("status = %d, want 400", rec.Code)
	}
	var got struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Error.Message != "model is required" || got.Error.Type != "invalid_request_error" {
		t.Errorf("error = %+v", got.Error)
	}
}
