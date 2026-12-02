package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// GO-609: initial declarations block the suite before any sends.
func TestReservedFileMetadataInConfiguration(t *testing.T) {
	for _, name := range []string{"getFilename", "getFilepath"} {
		t.Run(name, func(t *testing.T) {
			first := writeScenario(t, "GET http://example.test/first\nHTTP 200\n")
			second := writeScenario(t, "GET http://example.test/second\nHTTP 200\n")
			config := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(config, fmt.Appendf(nil, "version: 1\nvariables:\n  %s: forbidden-value\n", name), 0600); err != nil {
				t.Fatal(err)
			}
			for _, args := range [][]string{{"--var", name + "=forbidden-value"}, {"--config", config}} {
				fake := &fakeExecutor{}
				code, _, stderr := executeClocked(t, fake, append([]string{"test", first, second}, args...)...)
				if code != 2 || len(fake.calls) != 0 || !strings.Contains(stderr, "nome reservado") || !strings.Contains(stderr, name) || strings.Contains(stderr, "forbidden-value") {
					t.Fatalf("code=%d calls=%v stderr=%q", code, fake.calls, stderr)
				}
			}
		})
	}
}

// GO-609: late options and captures prevent even the first request of that file,
// but not the next file unless fail-fast was requested.
func TestReservedFileMetadataInScenario(t *testing.T) {
	for _, tc := range []struct{ label, declaration, position string }{
		{"options", "[Options]\nvariable: getFilename=forbidden-value\nHTTP 200\n", `01.httpgo":5:1`},
		{"capture", "HTTP 200\n[Captures]\ngetFilepath: header \"X-Probe\"\n", `01.httpgo":6:1`},
	} {
		for _, fast := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/fail-fast=%t", tc.label, fast), func(t *testing.T) {
				dir := t.TempDir()
				if err := os.WriteFile(filepath.Join(dir, "01.httpgo"), []byte("GET http://example.test/blocked\nHTTP 200\nGET http://example.test/late\n"+tc.declaration), 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "02.httpgo"), []byte("GET http://example.test/next\nHTTP 200\n"), 0600); err != nil {
					t.Fatal(err)
				}
				args := []string{"test", dir}
				if fast {
					args = append(args, "--fail-fast")
				}
				recorder := &recordingExecutor{statuses: []int{200}}
				code, _, stderr := executeClocked(t, recorder, args...)
				if code != 2 || !strings.Contains(stderr, tc.position) || !strings.Contains(stderr, "nome reservado") || strings.Contains(stderr, "forbidden-value") {
					t.Fatalf("code=%d stderr=%q", code, stderr)
				}
				if fast && len(recorder.requests) != 0 || !fast && (len(recorder.requests) != 1 || recorder.requests[0].URL != "http://example.test/next") {
					t.Fatalf("unexpected requests: %+v", recorder.requests)
				}
			})
		}
	}
}
