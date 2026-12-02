package e2e

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

func fileMetadataScenario(t *testing.T, cwd, path, source string) string {
	t.Helper()
	path = filepath.FromSlash(path)
	if err := os.MkdirAll(filepath.Join(cwd, filepath.Dir(path)), 0700); err != nil {
		t.Fatal(err)
	}
	return configFile(t, cwd, path, source)
}

// GO-605 and GO-606: exercise the published example with the binary's own CWD.
func TestFileMetadataByBinary(t *testing.T) {
	type identifiers struct{ name, path string }
	var mu sync.Mutex
	var received []identifiers
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		received = append(received, identifiers{req.Header.Get("X-Cenario"), req.Header.Get("X-Cenario-Caminho")})
		mu.Unlock()
		if req.Method != http.MethodGet || req.URL.Path != "/health" {
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	example, err := os.ReadFile("../../testdata/scenarios/scenario_file_metadata.httpgo")
	if err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	source := strings.ReplaceAll(string(example), "http://localhost:8080", server.URL)
	first := fileMetadataScenario(t, cwd, "tests/clientes/criar.httpgo", source)
	fileMetadataScenario(t, cwd, "tests/pedidos/criar.httpgo", source)
	clientes := identifiers{"criar", "tests/clientes/criar"}
	pedidos := identifiers{"criar", "tests/pedidos/criar"}
	for _, tc := range []struct {
		name, path string
		want       []identifiers
	}{
		{"suite", "tests/", []identifiers{clientes, clientes, pedidos, pedidos}},
		{"absolute", first, []identifiers{clientes, clientes}},
		{"relative", filepath.FromSlash("./tests/pedidos/../clientes/criar.httpgo"), []identifiers{clientes, clientes}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, out, stderr := runConfig(t, cwd, "test", tc.path)
			mu.Lock()
			got := received
			received = nil
			mu.Unlock()
			if code != 0 || stderr != "" || strings.Count(out, "validadas=2") != len(tc.want)/2 || !slices.Equal(got, tc.want) {
				t.Fatalf("code=%d out=%q stderr=%q received=%v want=%v", code, out, stderr, got, tc.want)
			}
		})
	}
}

// GO-609: late declarations block the whole file; initial ones block the suite.
func TestReservedFileMetadataByBinary(t *testing.T) {
	var mu sync.Mutex
	var sent []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		sent = append(sent, req.URL.Path)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	for _, tc := range []struct {
		name, suffix, position string
		flags                  []string
		want                   []string
	}{
		{"CLI variable", "HTTP 200\n", "", []string{"--var", "getFilepath=forbidden-value"}, nil},
		{"options", "[Options]\nvariable: getFilename=forbidden-value\nHTTP 200\n", `01.httpgo":5:1`, nil, []string{"/next"}},
		{"capture", "HTTP 200\n[Captures]\ngetFilepath: header \"X-Scenario\"\n", `01.httpgo":6:1`, nil, []string{"/next"}},
		{"fail-fast", "HTTP 200\n[Captures]\ngetFilepath: header \"X-Scenario\"\n", `01.httpgo":6:1`, []string{"--fail-fast"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cwd := t.TempDir()
			fileMetadataScenario(t, cwd, "01.httpgo", "GET "+server.URL+"/blocked\nHTTP 200\nGET "+server.URL+"/late\n"+tc.suffix)
			fileMetadataScenario(t, cwd, "02.httpgo", "GET "+server.URL+"/next\nHTTP 200\n")
			code, out, stderr := runConfig(t, cwd, append([]string{"test", "."}, tc.flags...)...)
			mu.Lock()
			got := sent
			sent = nil
			mu.Unlock()
			if code != 2 || !strings.Contains(stderr, "nome reservado") || !strings.Contains(stderr, tc.position) || strings.Contains(out+stderr, "forbidden-value") || !slices.Equal(got, tc.want) {
				t.Fatalf("code=%d out=%q stderr=%q sent=%v want=%v", code, out, stderr, got, tc.want)
			}
			if tc.position == "" && out != "" || tc.position != "" && !strings.Contains(out, `resumo "01.httpgo": total=2 iniciadas=0`) {
				t.Fatalf("unexpected summary: %q", out)
			}
		})
	}
}

func TestFileMetadataHelpAndDocs(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"test", "--help"}} {
		code, out, stderr := run(t, args...)
		if code != 0 || stderr != "" || !strings.Contains(out, "Extensão HTTPGo: {{getFilename}} e {{getFilepath}}") || !strings.Contains(out, "sem caminho relativo é erro 2") {
			t.Fatalf("args=%v code=%d out=%q stderr=%q", args, code, out, stderr)
		}
	}
	assertDocumentContains(t, "docs/subset.md", "{{getFilename}}", "{{getFilepath}}", "extensão HTTPGo", "sem a última extensão", "--render-files", "--render-asserts", "antes de enviar", "sem percent-encoding implícito")
	assertDocumentContains(t, "docs/compatibility.md", "{{getFilename}}", "{{getFilepath}}", "Não fazem parte do subconjunto compartilhado com Hurl 8.0.0 nem do corpus diferencial")
}
