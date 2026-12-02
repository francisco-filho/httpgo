package suite

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"capimgrosso.com/httpgo/internal/runner"
)

const fileMetadataStep = "GET http://example.test/probe\nX-Cenario: {{getFilename}}\nX-Cenario-Caminho: {{getFilepath}}\n"

type fileIdentifiers struct{ name, path string }

// GO-605, GO-606 and GO-610: identifiers are stable across steps and discovery modes.
func TestFileMetadataThroughDiscovery(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	steps := fileMetadataStep + "HTTP 200\n" + fileMetadataStep + "HTTP 200\n"
	fixture(t, dir, "tests/clientes/criar.httpgo", steps)
	fixture(t, dir, "tests/pedidos/criar.httpgo", steps)
	versioned := fixture(t, dir, "versioned/fixtures.v1/criar.v2.httpgo", steps)
	fixture(t, dir, "versioned/fixtures.v1/criar", steps)

	for _, tc := range []struct {
		label, input string
		want         []fileIdentifiers
	}{
		{"homonyms", "tests", []fileIdentifiers{{"criar", "tests/clientes/criar"}, {"criar", "tests/pedidos/criar"}}},
		{"directory", "versioned", []fileIdentifiers{{"criar.v2", "versioned/fixtures.v1/criar.v2"}}},
		{"absolute", versioned, []fileIdentifiers{{"criar.v2", "versioned/fixtures.v1/criar.v2"}}},
		{"relative", filepath.FromSlash("./versioned/fixtures.v1/../fixtures.v1/criar.v2.httpgo"), []fileIdentifiers{{"criar.v2", "versioned/fixtures.v1/criar.v2"}}},
		{"no extension", "versioned/fixtures.v1/criar", []fileIdentifiers{{"criar", "versioned/fixtures.v1/criar"}}},
	} {
		t.Run(tc.label, func(t *testing.T) {
			var received []fileIdentifiers
			s := New(runner.New(executeFunc(func(_ context.Context, req runner.Request) (runner.Response, error) {
				received = append(received, fileIdentifiers{req.Headers[0].Value, req.Headers[1].Value})
				return runner.Response{Status: 200}, nil
			}), nil))
			files, err := s.Discover(t.Context(), []string{tc.input})
			if err != nil {
				t.Fatal(err)
			}
			result := s.Run(t.Context(), files, Options{}, nil)
			var want []fileIdentifiers
			for _, identifiers := range tc.want {
				want = append(want, identifiers, identifiers)
			}
			if result.Code != 0 || !slices.Equal(received, want) {
				t.Fatalf("input=%q code=%d received=%v want=%v", tc.input, result.Code, received, want)
			}
		})
	}
}

// GO-607: retrying a transient divergence keeps file identifiers and metrics.
func TestFileMetadataThroughPolling(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	fixture(t, dir, "tests/criar.httpgo", fileMetadataStep+"[Options]\nretry: 2\nretry-interval: 0\nHTTP 200\n"+fileMetadataStep+"HTTP 200\n")
	var received []fileIdentifiers
	s := New(runner.New(executeFunc(func(_ context.Context, req runner.Request) (runner.Response, error) {
		received = append(received, fileIdentifiers{req.Headers[0].Value, req.Headers[1].Value})
		if len(received) == 1 {
			return runner.Response{Status: 503}, nil
		}
		return runner.Response{Status: 200}, nil
	}), nil))
	files, err := s.Discover(t.Context(), []string{"tests"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.RunFile(t.Context(), files[0], runner.Options{})
	want := []fileIdentifiers{{"criar", "tests/criar"}, {"criar", "tests/criar"}, {"criar", "tests/criar"}}
	if err != nil || got.Err != nil || got.Diverged || !slices.Equal(received, want) {
		t.Fatalf("received=%v want=%v result=%+v err=%v", received, want, got, err)
	}
	if got.Attempts != (runner.AttemptSummary{Started: 3, Completed: 3, StatusChecks: 3}) || len(got.Entries) != 2 || got.Entries[0].Attempts != 2 || got.Entries[1].Attempts != 1 {
		t.Fatalf("unexpected polling metrics: %+v", got)
	}
}
