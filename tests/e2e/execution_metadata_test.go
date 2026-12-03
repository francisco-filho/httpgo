package e2e

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// GO-614: the published example sends the same values in both steps and in
// retry attempts; suite files and a rerun do not share their UUIDs.
func TestExecutionMetadataByBinary(t *testing.T) {
	type execution struct{ date, id string }
	type observation struct {
		path string
		execution
	}
	var mu sync.Mutex
	var received []observation
	perPath := make(map[string]int)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if req.Method != http.MethodGet || !slices.Contains([]string{"/first/health", "/second/health"}, req.URL.Path) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		received = append(received, observation{req.URL.Path, execution{req.Header.Get("X-Inicio-Cenario"), req.Header.Get("X-Execucao-Cenario")}})
		perPath[req.URL.Path]++
		if perPath[req.URL.Path]%3 == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	example, err := os.ReadFile("../../testdata/scenarios/scenario_execution_metadata.httpgo")
	if err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	source := strings.Replace(string(example), "HTTP 200", "[Options]\nretry: 1\nretry-interval: 0\nHTTP 200", 1)
	first := configFile(t, cwd, "01.httpgo", strings.ReplaceAll(source, "http://localhost:8080", server.URL+"/first"))
	configFile(t, cwd, "02.httpgo", strings.ReplaceAll(source, "http://localhost:8080", server.URL+"/second"))
	for _, tc := range []struct {
		input string
		files int
	}{{".", 2}, {first, 1}} {
		code, out, stderr := runConfig(t, cwd, "test", tc.input)
		if code != 0 || stderr != "" || strings.Count(out, "validadas=2") != tc.files || strings.Count(out, "[tentativas=2]") != tc.files {
			t.Fatalf("input=%q code=%d stdout=%q stderr=%q", tc.input, code, out, stderr)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(received) != 9 {
		t.Fatalf("want 9 requests, got %v", received)
	}
	ids := make(map[string]bool)
	for i, path := range []string{"/first/health", "/second/health", "/first/health"} {
		group := received[3*i : 3*(i+1)]
		want := observation{path, group[0].execution}
		start, err := time.Parse(time.RFC3339, want.date)
		if err != nil || start.In(time.Local).Format(time.RFC3339) != want.date {
			t.Fatalf("execution %d: start %q is not local RFC 3339 with second precision", i, want.date)
		}
		if !e2eFunctionUUID.MatchString(want.id) || ids[want.id] {
			t.Fatalf("execution %d: invalid or repeated UUID v4 %q", i, want.id)
		}
		ids[want.id] = true
		for _, got := range group {
			if got != want {
				t.Fatalf("execution %d: requests=%v, want only %+v", i, group, want)
			}
		}
	}
}

// GO-617: exercise both types of client payload and the assertion profile
// against the real HTTP server, including a reference to a provisional capture.
func TestExecutionMetadataJSONByBinary(t *testing.T) {
	const payload = `{"date":{{getExecutionDate}},"id":{{getExecutionId}}}`
	const dynamic = `HTTP 200
[Captures]
nonce: jsonpath "$.nonce"
[Asserts]
header "X-Echo" == "{{getExecutionId}}/{{nonce}}"
jsonpath "$.meta" == ` + payload + "\n"
	for _, tc := range []struct {
		name, body, expected string
		flags                []string
		code                 int
		literal              bool
	}{
		{"inline", payload, dynamic, []string{"--render-asserts"}, 0, false},
		{"external rendered", "file,payload.json;", dynamic, []string{"--render-files", "--render-asserts"}, 0, false},
		{"external literal", "file,payload.json;", "HTTP 200\n", nil, 0, true},
		{"dynamic assertions disabled", payload, dynamic, nil, 2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				calls.Add(1)
				body, err := io.ReadAll(req.Body)
				date, id := req.Header.Get("X-Inicio-Cenario"), req.Header.Get("X-Execucao-Cenario")
				if err != nil || req.Method != http.MethodPost || date == "" || !e2eFunctionUUID.MatchString(id) {
					t.Errorf("method=%q date=%q ID=%q read error=%v", req.Method, date, id, err)
				}
				if tc.literal {
					if string(body) != payload {
						t.Errorf("body=%q want literal %q", body, payload)
					}
				} else {
					var got map[string]string
					if err := json.Unmarshal(body, &got); err != nil || len(got) != 2 || got["date"] != date || got["id"] != id {
						t.Errorf("body=%q want strings %q and %q, err=%v", body, date, id, err)
					}
				}
				w.Header().Set("X-Echo", id+"/probe")
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprintf(w, `{"nonce":"probe","meta":{"date":%q,"id":%q}}`, date, id)
			}))
			defer server.Close()
			cwd := t.TempDir()
			configFile(t, cwd, "payload.json", payload)
			file := configFile(t, cwd, "sample.httpgo", "POST "+server.URL+"\nContent-Type: application/json\n"+
				"X-Inicio-Cenario: {{getExecutionDate}}\nX-Execucao-Cenario: {{getExecutionId}}\n"+tc.body+"\n"+tc.expected)
			code, out, stderr := runConfig(t, cwd, append([]string{"test", file}, tc.flags...)...)
			if code != tc.code || code == 0 && (calls.Load() != 1 || stderr != "" || !strings.Contains(out, "validadas=1")) ||
				code == 2 && (calls.Load() != 0 || stderr == "" || !prevalidationSummary(out)) {
				t.Fatalf("code=%d requests=%d stdout=%q stderr=%q", code, calls.Load(), out, stderr)
			}
		})
	}
}

// GO-618: each reserved name is checked before any send in its affected scope.
func TestReservedExecutionMetadataByBinary(t *testing.T) {
	const withheld = "value-not-for-diagnostics"
	var mu sync.Mutex
	var received []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		received = append(received, req.URL.Path)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	for _, name := range []string{"getExecutionDate", "getExecutionId"} {
		for _, tc := range []struct {
			label, suffix, position string
			flags                   []string
			want                    []string
		}{
			{"initial", "HTTP 200\n", "", []string{"--var", name + "=" + withheld}, nil},
			{"options", "[Options]\nvariable: " + name + "=" + withheld + "\nHTTP 200\n", `01.httpgo":5:1`, nil, []string{"/next"}},
			{"capture", "HTTP 200\n[Captures]\n" + name + ": header \"" + withheld + "\"\n", `01.httpgo":6:1`, nil, []string{"/next"}},
		} {
			t.Run(name+"/"+tc.label, func(t *testing.T) {
				cwd := t.TempDir()
				configFile(t, cwd, "01.httpgo", "GET "+server.URL+"/blocked\nHTTP 200\nGET "+server.URL+"/late\n"+tc.suffix)
				configFile(t, cwd, "02.httpgo", "GET "+server.URL+"/next\nHTTP 200\n")
				code, out, stderr := runConfig(t, cwd, append([]string{"test", "."}, tc.flags...)...)
				mu.Lock()
				got := received
				received = nil
				mu.Unlock()
				if code != 2 || !strings.Contains(stderr, "nome reservado para metadados da execução") || !strings.Contains(stderr, name) ||
					!strings.Contains(stderr, tc.position) || strings.Contains(out+stderr, withheld) || !slices.Equal(got, tc.want) {
					t.Fatalf("code=%d stdout=%q stderr=%q requests=%v want=%v", code, out, stderr, got, tc.want)
				}
				if tc.position == "" && out != "" || tc.position != "" && !strings.Contains(out, `resumo "01.httpgo": total=2 iniciadas=0`) {
					t.Fatalf("unexpected summary: %q", out)
				}
			})
		}
	}
}

func TestExecutionMetadataHelpAndDocs(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"test", "--help"}} {
		code, out, stderr := run(t, args...)
		if code != 0 || stderr != "" || !strings.Contains(out, "Extensão HTTPGo: {{getExecutionDate}}") ||
			!strings.Contains(out, "{{getExecutionId}} (UUID v4)") || !strings.Contains(out, "uma vez por execução de arquivo") ||
			!strings.Contains(out, "Redefinir esses nomes é erro 2") {
			t.Fatalf("args=%v code=%d stdout=%q stderr=%q", args, code, out, stderr)
		}
	}
	assertDocumentContains(t, "docs/subset.md", "{{getExecutionDate}}", "{{getExecutionId}}", "sem garantia absoluta contra colisões", "--render-files", "--render-asserts")
	assertDocumentContains(t, "docs/compatibility.md", "{{getExecutionDate}}", "{{getExecutionId}}", "não fazem parte do subconjunto compartilhado com Hurl nem do corpus diferencial")
}
