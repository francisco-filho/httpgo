package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"capimgrosso.com/httpgo/internal/parser"
	"capimgrosso.com/httpgo/internal/query"
	"capimgrosso.com/httpgo/internal/template"
)

const executionHeaders = "X-Start: {{getExecutionDate}}\nX-Run: {{getExecutionId}}\n"

func executionTestTime() time.Time {
	return time.Date(2026, 11, 30, 9, 34, 56, 987654321, time.FixedZone("-03", -3*60*60))
}

// GO-614: advancing time between attempts and steps leaves their common start
// and ID unchanged. newUuid still generates independently for each occurrence.
func TestExecutionMetadataSurvivesPollingAndSteps(t *testing.T) {
	const fresh = "X-Fresh: {{newUuid}}/{{newUuid}}\n"
	s := pollingScenario(t, "GET http://example.test/poll\n"+executionHeaders+fresh+"[Options]\nretry: 1\nretry-interval: 0\nHTTP 200\n"+
		"GET http://example.test/next\n"+executionHeaders+fresh+"HTTP 200\n")
	now := executionTestTime()
	var requests []Request
	r := NewWithClock(executorFunc(func(_ context.Context, req Request) (Response, error) {
		requests = append(requests, req)
		now = now.Add(time.Second)
		if len(requests) == 1 {
			return Response{Status: 503}, nil
		}
		return Response{Status: 200}, nil
	}), nil, nil, func() time.Time { return now })
	got := r.Run(t.Context(), s)
	if got.Err != nil || got.Diverged || len(requests) != 3 || len(got.Entries) != 2 || got.Entries[0].Attempts != 2 {
		t.Fatalf("result=%+v requests=%+v", got, requests)
	}
	id := requests[0].Headers[1].Value
	if !functionUUID.MatchString(id) {
		t.Fatalf("execution ID %q is not a canonical UUID v4", id)
	}
	seen := map[string]bool{id: true}
	for i, req := range requests {
		if req.Headers[0].Value != "2026-11-30T09:34:56-03:00" || req.Headers[1].Value != id {
			t.Fatalf("request %d: headers=%v, want initial date and ID %q", i, req.Headers, id)
		}
		if i == 1 {
			if req.Headers[2].Value != requests[0].Headers[2].Value {
				t.Fatalf("retry changed prepared newUuid values: %v", req.Headers)
			}
			continue
		}
		for _, value := range strings.Split(req.Headers[2].Value, "/") {
			if !functionUUID.MatchString(value) || seen[value] {
				t.Fatalf("request %d: newUuid value %q is invalid or repeated", i, value)
			}
			seen[value] = true
		}
	}
	if len(seen) != 5 {
		t.Fatalf("want one execution UUID and four newUuid values, got %v", seen)
	}
}

// GO-615: neither the first reference in a later step nor its newDate changes
// the start registered before preparation of the first request.
func TestExecutionDateIsNotComputedOnFirstReference(t *testing.T) {
	now := executionTestTime()
	clock := func() time.Time { return now }
	renderer, err := template.NewWithClock(nil, nil, clock)
	if err != nil {
		t.Fatal(err)
	}
	s := pollingScenario(t, "POST http://example.test/first\nfile,payload.json;\nHTTP 200\n"+
		"GET http://example.test/next\nX-Start: {{getExecutionDate}}\nX-Now: {{newDate}}\nHTTP 200\n")
	var requests []Request
	r := NewWithClock(executorFunc(func(_ context.Context, req Request) (Response, error) {
		requests = append(requests, req)
		now = now.Add(5 * time.Second)
		return Response{Status: 200}, nil
	}), renderer, nil, clock)
	r.readFile = func(context.Context, string) ([]byte, error) {
		now = now.Add(time.Second)
		return []byte(`{}`), nil
	}
	got := r.Run(t.Context(), s)
	if got.Err != nil || got.Diverged || len(requests) != 2 {
		t.Fatalf("result=%+v requests=%+v", got, requests)
	}
	headers := requests[1].Headers
	if headers[0].Value != "2026-11-30T09:34:56-03:00" || headers[1].Value != "2026-11-30T09:35:02-03:00" {
		t.Fatalf("later step headers=%v, want initial date and current newDate", headers)
	}
}

// GO-617: JSON uses strings and assertions combine execution metadata with a
// provisional capture. The flags for external bodies and assertions are independent.
func TestExecutionMetadataInJSONAndStagedAssertions(t *testing.T) {
	const payload = `{"date":{{getExecutionDate}},"id":{{getExecutionId}}}`
	const literal = `{{getExecutionDate}}/{{getExecutionId}}/{{chosen}}`
	const assertions = "[Captures]\nchosen: jsonpath \"$.chosen\"\n[Asserts]\nheader \"X-Echo\" == \"" + literal + "\"\n"
	const jsonAssertion = `jsonpath "$.meta" == ` + payload + "\n"
	const step = "POST http://example.test\n" + executionHeaders
	if _, err := parser.Parse("sample.hurl", strings.NewReader(step+"HTTP 200\n[Asserts]\n"+jsonAssertion)); err == nil {
		t.Fatal("unquoted JSON assertion placeholders accepted without --render-asserts")
	}
	for _, tc := range []struct {
		name, body                 string
		renderFiles, renderAsserts bool
	}{
		{"inline JSON", payload, false, true},
		{"external rendered", "file,payload.json;", true, true},
		{"external literal", "file,payload.json;", false, true},
		{"literal assertions", "file,payload.json;", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := step + tc.body + "\nHTTP 200\n" + assertions
			if tc.renderAsserts {
				source += jsonAssertion
			}
			s, err := parser.ParseWithOptions("sample.hurl", strings.NewReader(source), parser.ParseOptions{RenderAsserts: tc.renderAsserts})
			if err != nil {
				t.Fatal(err)
			}
			s.OriginDir = t.TempDir()
			if err := os.WriteFile(filepath.Join(s.OriginDir, "payload.json"), []byte(payload), 0600); err != nil {
				t.Fatal(err)
			}
			r := NewWithClock(executorFunc(func(_ context.Context, req Request) (Response, error) {
				date, id := req.Headers[0].Value, req.Headers[1].Value
				if tc.body == "file,payload.json;" && !tc.renderFiles {
					if string(req.Body) != payload {
						t.Fatalf("body=%q want literal %q", req.Body, payload)
					}
				} else {
					var body map[string]string
					if err := json.Unmarshal(req.Body, &body); err != nil || body["date"] != date || body["id"] != id {
						t.Fatalf("body=%q want strings %q and %q, err=%v", req.Body, date, id, err)
					}
				}
				echo := literal
				if tc.renderAsserts {
					echo = date + "/" + id + "/token"
				}
				return Response{Status: 200, Headers: []query.HeaderValue{{Name: "X-Echo", Value: echo}},
					Body: fmt.Appendf(nil, `{"chosen":"token","meta":{"date":%q,"id":%q}}`, date, id)}, nil
			}), nil, nil, executionTestTime)
			got := r.RunWithOptions(t.Context(), s, Options{RenderFiles: tc.renderFiles, RenderAsserts: tc.renderAsserts})
			if got.Err != nil || got.Diverged || got.Attempts.Started != 1 || got.Entries[0].Outcome != Passed {
				t.Fatalf("result=%+v", got)
			}
		})
	}
}
