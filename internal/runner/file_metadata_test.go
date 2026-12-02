package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"capimgrosso.com/httpgo/internal/parser"
	"capimgrosso.com/httpgo/internal/query"
	"capimgrosso.com/httpgo/internal/template"
)

// GO-608: inline JSON, opt-in external JSON and multipart share the file values.
func TestFileMetadataInRequestBodies(t *testing.T) {
	const payload = `{"name":{{getFilename}},"path":"prefix/{{getFilepath}}"}`
	const path = `cases/quoted"name/true`
	for _, tc := range []struct {
		name, body string
		render     bool
	}{
		{"inline JSON", payload, false},
		{"external literal", "file,payload.json;", false},
		{"external rendered", "file,payload.json;", true},
		{"multipart", "[MultipartFormData]\nlabel: {{getFilename}}:{{getFilepath}}\nfile: file,payload.json;", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := pollingScenario(t, "POST http://example.test/{{getFilename}}\nX-Scenario: {{getFilepath}}\n"+tc.body+"\nHTTP 200\n")
			s.OriginDir = t.TempDir()
			if err := os.WriteFile(filepath.Join(s.OriginDir, "payload.json"), []byte(payload), 0600); err != nil {
				t.Fatal(err)
			}
			r := New(executorFunc(func(_ context.Context, req Request) (Response, error) {
				if req.URL != "http://example.test/true" || len(req.Headers) != 1 || req.Headers[0].Value != path {
					t.Fatalf("URL=%q headers=%+v", req.URL, req.Headers)
				}
				switch tc.name {
				case "multipart":
					if req.Multipart == nil || len(req.Multipart.Parts) != 2 || req.Multipart.Parts[0].Value != "true:"+path || req.Multipart.Parts[1].Filename != "payload.json" {
						t.Fatalf("multipart=%+v", req.Multipart)
					}
					data, err := io.ReadAll(req.Multipart.Source)
					if err != nil || string(data) != payload {
						t.Fatalf("file part=%q err=%v", data, err)
					}
				case "external literal":
					if string(req.Body) != payload {
						t.Fatalf("body=%q want literal %q", req.Body, payload)
					}
				default:
					var got map[string]any
					want := map[string]any{"name": "true", "path": "prefix/" + path}
					if err := json.Unmarshal(req.Body, &got); err != nil || !reflect.DeepEqual(got, want) {
						t.Fatalf("body=%q got=%v want=%v err=%v", req.Body, got, want, err)
					}
				}
				return Response{Status: 200}, nil
			}), nil)
			result := r.RunWithOptions(t.Context(), s, Options{RenderFiles: tc.render, File: template.FileMetadata{Filename: "true", Filepath: path, HasFilepath: true}})
			if result.Err != nil || result.Diverged || result.Attempts.Started != 1 || result.Entries[0].Outcome != Passed {
				t.Fatalf("result=%+v", result)
			}
		})
	}
}

// GO-608: captures bind with the confirmed session, then assertions see both the
// file values and provisional captures. Without opt-in, dynamic paths are rejected.
func TestFileMetadataInStagedAssertions(t *testing.T) {
	const source = `GET http://example.test
HTTP 200
[Captures]
chosen: jsonpath "$.items[?(@.name=={{getFilename}})].id"
[Asserts]
header "X-Path" == "{{getFilepath}}/{{chosen}}"
jsonpath "$.items[?(@.path=='{{getFilepath}}')].id" == {{chosen}}
jsonpath "$.meta" == {"name":{{getFilename}},"path":{{getFilepath}}}
GET http://example.test/{{chosen}}`
	if _, err := parser.Parse("sample.hurl", strings.NewReader(source)); err == nil || !strings.Contains(err.Error(), "não suportada") {
		t.Fatalf("dynamic query without opt-in: %v", err)
	}
	calls := 0
	r := New(executorFunc(func(_ context.Context, req Request) (Response, error) {
		calls++
		if calls == 2 && req.URL != "http://example.test/id-7" {
			t.Fatalf("URL=%q", req.URL)
		}
		return Response{
			Status:  200,
			Body:    []byte(`{"items":[{"name":"true","path":"scenarios/true","id":"id-7"},{"name":true,"id":"wrong-type"}],"meta":{"name":"true","path":"scenarios/true"}}`),
			Headers: []query.HeaderValue{{Name: "X-Path", Value: "scenarios/true/id-7"}},
		}, nil
	}), nil)
	result := r.RunWithOptions(t.Context(), dynamicScenario(t, source), Options{RenderAsserts: true, File: template.FileMetadata{Filename: "true", Filepath: "scenarios/true", HasFilepath: true}})
	if result.Err != nil || result.Diverged || calls != 2 {
		t.Fatalf("calls=%d result=%+v", calls, result)
	}
}

// GO-611 and GO-612: only the affected step is blocked, before an attempt.
func TestUnavailableFilepathStopsBeforeHTTP(t *testing.T) {
	const first = "GET http://example.test/first\nX-Scenario: {{getFilename}}\nHTTP 200\n"
	const request = " http://example.test/blocked\n[Options]\nretry: 2\nretry-interval: 0\n"
	const blocked = "GET" + request
	for _, tc := range []struct {
		name, step, posFile string
		line, col           int
		renderFiles         bool
	}{
		{"request URL", "GET http://example.test/{{getFilepath}}\nHTTP 200\n", "dynamic.hurl", 4, 25, false},
		{"external body", "POST" + request + "file,payload.json;\nHTTP 200\n", "payload.json", 2, 1, true},
		{"JSON expected", blocked + "HTTP 200\n[Asserts]\n" + `jsonpath "$" == {{getFilepath}}` + "\n", "dynamic.hurl", 10, 1, false},
		{"header expected", blocked + "HTTP 200\n[Asserts]\n" + `header "X" == "{{ getFilepath }}"` + "\n", "dynamic.hurl", 10, 1, false},
		{"body expected", blocked + "HTTP 200\n[Asserts]\n" + `body contains "{{getFilepath}}"` + "\n", "dynamic.hurl", 10, 1, false},
		{"regex expected", blocked + "HTTP 200\n[Asserts]\n" + `regex "(x)" == "{{getFilepath}}"` + "\n", "dynamic.hurl", 10, 13, false},
		{"assertion filter", blocked + "HTTP 200\n[Asserts]\n" + `jsonpath "$[?(@.key=={{missing}})].x[?(@.id=='{{getFilepath}}')]" exists` + "\n", "dynamic.hurl", 10, 11, false},
		{"capture filter", blocked + "HTTP 200\n[Captures]\n" + `id: jsonpath "$[?(@.key=={{getFilepath}})].id"` + "\n", "dynamic.hurl", 10, 15, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := dynamicScenario(t, first+tc.step+"GET http://example.test/never")
			var sent []Request
			r := New(executorFunc(func(_ context.Context, req Request) (Response, error) {
				sent = append(sent, req)
				return Response{Status: 200}, nil
			}), nil)
			r.readFile = func(context.Context, string) ([]byte, error) { return []byte("[\n{{getFilepath}}\n]"), nil }
			got := r.RunWithOptions(t.Context(), s, Options{RenderFiles: tc.renderFiles, RenderAsserts: true, File: template.FileMetadata{Filename: "criar"}})
			if len(sent) != 1 || sent[0].URL != "http://example.test/first" || sent[0].Headers[0].Value != "criar" {
				t.Fatalf("sent=%+v", sent)
			}
			var failure *RenderError
			wantPos := parser.Position{File: tc.posFile, Line: tc.line, Column: tc.col}
			if !errors.As(got.Err, &failure) || failure.Detail != template.FilepathUnavailable || failure.Position != wantPos || got.ErrorPosition != wantPos {
				t.Fatalf("err=%v position=%+v want=%+v", got.Err, got.ErrorPosition, wantPos)
			}
			if tc.renderFiles && (failure.Reference == nil || failure.Reference.File != "dynamic.hurl" || failure.Reference.Line != 8) {
				t.Fatalf("missing scenario reference: %+v", failure.Reference)
			}
			if got.Diverged || got.Summary.Started != 1 || got.Summary.NotStarted != 2 || got.Attempts != (AttemptSummary{Started: 1, Completed: 1, StatusChecks: 1}) || len(got.Entries) != 2 || got.Entries[0].Outcome != Passed || got.Entries[1].Outcome != RenderFailed || got.Entries[1].Attempts != 0 {
				t.Fatalf("result=%+v", got)
			}
		})
	}
}

func TestUnavailableFilepathDoesNotActivateLiteralsOrOtherReferences(t *testing.T) {
	for _, tc := range []struct {
		assertion, body string
		renderAsserts   bool
		want            Outcome
	}{
		{`body contains "{{getFilepath}}"`, `{{getFilepath}}`, false, Passed},
		{`jsonpath "$" == "{{getFilepath}}"`, `"{{getFilepath}}"`, false, Passed},
		{`regex "({{getFilepath}})" exists`, `{{getFilepath}}`, true, Passed},
		{`jsonpath "$" == {{ missing }}`, `"irrelevant"`, true, JSONFailed},
	} {
		t.Run(tc.assertion, func(t *testing.T) {
			s, err := parser.ParseWithOptions("literal.httpgo", strings.NewReader("GET http://example.test\nHTTP 200\n[Asserts]\n"+tc.assertion), parser.ParseOptions{RenderAsserts: tc.renderAsserts})
			if err != nil {
				t.Fatal(err)
			}
			r := New(executorFunc(func(context.Context, Request) (Response, error) {
				return Response{Status: 200, Body: []byte(tc.body)}, nil
			}), nil)
			result := r.RunWithOptions(t.Context(), s, Options{RenderAsserts: tc.renderAsserts, File: template.FileMetadata{Filename: "literal"}})
			if result.Attempts.Started != 1 || len(result.Entries) != 1 || result.Entries[0].Outcome != tc.want || tc.want == Passed && result.Err != nil {
				t.Fatalf("result=%+v want outcome=%v", result, tc.want)
			}
		})
	}
}

// GO-613: metadata does not bypass final URL and header validation or protection.
func TestFileMetadataKeepsRequestValidationAndProtection(t *testing.T) {
	const secret = "wire-private"
	for _, tc := range []struct{ name, source, filename, path string }{
		{"URL space", "GET http://example.test/{{getFilepath}}", "case", "folder/" + secret + " with space"},
		{"header CRLF", "GET http://example.test\nX-Scenario: {{getFilename}}", secret + "\r\nInjected: bad", "folder/case"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := template.New([]string{"token=" + secret}, []string{"token"})
			if err != nil {
				t.Fatal(err)
			}
			s, err := parser.Parse("scenarios/"+secret+".httpgo", strings.NewReader(tc.source))
			if err != nil {
				t.Fatal(err)
			}
			r := NewWithRenderer(executorFunc(func(context.Context, Request) (Response, error) {
				t.Fatal("invalid metadata reached executor")
				return Response{}, nil
			}), c, nil)
			result := r.RunWithOptions(t.Context(), s, Options{File: template.FileMetadata{Filename: tc.filename, Filepath: tc.path, HasFilepath: true}})
			var render *RenderError
			if !errors.As(result.Err, &render) || result.Attempts.Started != 0 || result.Entries[0].Outcome != RenderFailed || render.Position.Line == 0 || render.Position.Column == 0 {
				t.Fatalf("result=%+v", result)
			}
			diagnostic := fmt.Sprintf("%v %+v %+v", render, render.Position, result.Entries[0].Diagnostic)
			for _, unexpected := range []string{secret, "%20", "%0D", "Injected: bad"} {
				if strings.Contains(diagnostic, unexpected) {
					t.Fatalf("diagnostic=%q leaked %q", diagnostic, unexpected)
				}
			}
		})
	}
}
