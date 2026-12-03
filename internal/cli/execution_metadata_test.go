package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// GO-618: both reserved names block the suite as initial variables, or only
// the affected file if declared even in a late [Options] or [Captures] section.
func TestReservedExecutionMetadataScope(t *testing.T) {
	const withheld = "value-not-for-diagnostics"
	const firstStep = "GET http://example.test/blocked\nHTTP 200\n"
	for _, name := range []string{"getExecutionDate", "getExecutionId"} {
		for _, source := range []string{"cli", "config", "options", "capture"} {
			t.Run(name+"/"+source, func(t *testing.T) {
				dir := t.TempDir()
				first, second := filepath.Join(dir, "01.httpgo"), filepath.Join(dir, "02.httpgo")
				contents := firstStep
				args := []string{"test", first, second}
				var position string
				switch source {
				case "cli":
					args = append(args, "--var", name+"="+withheld)
				case "config":
					config := filepath.Join(dir, "config.yaml")
					if err := os.WriteFile(config, []byte("version: 1\nvariables:\n  "+name+": "+withheld+"\n"), 0600); err != nil {
						t.Fatal(err)
					}
					args = append(args, "--config", config)
				case "options":
					contents += "GET http://example.test/also-blocked\n[Options]\nvariable: " + name + "=" + withheld + "\nHTTP 200\n"
					position = `01.httpgo":5:1`
				case "capture":
					contents += "GET http://example.test/also-blocked\nHTTP 200\n[Captures]\n" + name + ": header \"" + withheld + "\"\n"
					position = `01.httpgo":6:1`
				}
				if err := os.WriteFile(first, []byte(contents), 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(second, []byte("GET http://example.test/next\nHTTP 200\n"), 0600); err != nil {
					t.Fatal(err)
				}
				executor := &recordingExecutor{statuses: []int{200}}
				code, _, stderr := executeClocked(t, executor, args...)
				if code != 2 || !strings.Contains(stderr, "nome reservado para metadados da execução") || !strings.Contains(stderr, name) ||
					!strings.Contains(stderr, position) || strings.Contains(stderr, withheld) {
					t.Fatalf("code=%d stderr=%q", code, stderr)
				}
				if position == "" {
					if len(executor.requests) != 0 {
						t.Fatalf("initial declaration must block the suite: %v", executor.requests)
					}
				} else if len(executor.requests) != 1 || executor.requests[0].URL != "http://example.test/next" {
					t.Fatalf("late declaration must block only the affected file: %v", executor.requests)
				}
			})
		}
	}
}
