package suite

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"capimgrosso.com/httpgo/internal/parser"
	"capimgrosso.com/httpgo/internal/runner"
)

const executionProbe = "\nX-Start: {{getExecutionDate}}\nX-Run: {{getExecutionId}}\nHTTP 200\n"

// GO-616 and GO-619: two files in one suite and a rerun of the first file
// each get their own metadata, even when all three start in the same second.
func TestExecutionMetadataAcrossSuiteAndRerun(t *testing.T) {
	for _, tc := range []struct {
		name string
		gap  time.Duration
	}{
		{"different seconds", time.Second},
		{"same second", 100 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			fixture(t, dir, "01.httpgo", "GET http://example.test/first"+executionProbe)
			fixture(t, dir, "02.httpgo", "GET http://example.test/second"+executionProbe)
			start := time.Date(2026, 11, 30, 9, 34, 56, 0, time.FixedZone("-03", -3*60*60))
			now := start.Add(-time.Hour)
			var requests []runner.Request
			r := runner.NewWithClock(executeFunc(func(_ context.Context, req runner.Request) (runner.Response, error) {
				requests = append(requests, req)
				return runner.Response{Status: 200}, nil
			}), nil, nil, func() time.Time { return now })
			s := New(r)
			files, err := s.Discover(t.Context(), []string{dir})
			if err != nil || len(files) != 2 {
				t.Fatalf("files=%v err=%v", files, err)
			}
			got := s.Run(t.Context(), files, Options{Loaded: func(_ string, _ int) error {
				// This callback runs after parsing and closing the file, but before the runner.
				now = start.Add(time.Duration(len(requests)) * tc.gap)
				return nil
			}}, nil)
			if got.Code != 0 || len(requests) != 2 {
				t.Fatalf("suite=%+v requests=%v", got, requests)
			}
			now = start.Add(2 * tc.gap)
			again, err := s.RunFile(t.Context(), files[0], runner.Options{})
			if err != nil || again.Err != nil || again.Diverged || len(requests) != 3 {
				t.Fatalf("rerun=%+v err=%v requests=%v", again, err, requests)
			}
			uuid := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
			ids := make(map[string]bool)
			for i, endpoint := range []string{"first", "second", "first"} {
				req := requests[i]
				want := start.Add(time.Duration(i) * tc.gap).Format(time.RFC3339)
				if req.URL != "http://example.test/"+endpoint || req.Headers[0].Value != want {
					t.Fatalf("request %d: got %v, want endpoint %q and start %q", i, req, endpoint, want)
				}
				id := req.Headers[1].Value
				if ids[id] || !uuid.MatchString(id) {
					t.Fatalf("request %d: invalid or duplicate UUID v4 %q", i, id)
				}
				ids[id] = true
			}
		})
	}
}

// GO-620: a late syntax error blocks the whole file, without starting a runner
// execution; the next file still starts and sends its own date.
func TestInvalidFileDoesNotStartExecution(t *testing.T) {
	dir := t.TempDir()
	fixture(t, dir, "01.httpgo", "GET http://example.test/blocked"+executionProbe+"GET\n")
	fixture(t, dir, "02.httpgo", "GET http://example.test/next"+executionProbe)
	var loaded bool
	var sent []runner.Request
	start := time.Date(2026, 11, 30, 9, 34, 56, 0, time.UTC)
	r := runner.NewWithClock(executeFunc(func(_ context.Context, req runner.Request) (runner.Response, error) {
		sent = append(sent, req)
		return runner.Response{Status: 200}, nil
	}), nil, nil, func() time.Time {
		if !loaded {
			t.Fatal("runner clock called before the valid file was loaded")
		}
		return start
	})
	s := New(r)
	files, err := s.Discover(t.Context(), []string{dir})
	if err != nil || len(files) != 2 {
		t.Fatalf("files=%v err=%v", files, err)
	}
	got := s.Run(t.Context(), files, Options{Loaded: func(name string, _ int) error {
		if !strings.HasSuffix(name, "02.httpgo") || loaded {
			t.Fatalf("unexpected successful load of %q", name)
		}
		loaded = true
		return nil
	}}, func(file FileResult, _ runner.Result, loadErr error) error {
		if file.State == Errored {
			var parseErr *parser.Error
			if !errors.As(loadErr, &parseErr) || parseErr.Position.Line != 5 || loaded {
				t.Fatalf("file=%+v load error=%v", file, loadErr)
			}
		}
		return nil
	})
	if got.Code != 2 || got.Files[0].State != Errored || got.Files[0].Attempts.Started != 0 || got.Files[1].State != Passed ||
		len(sent) != 1 || sent[0].URL != "http://example.test/next" || sent[0].Headers[0].Value != "2026-11-30T09:34:56Z" {
		t.Fatalf("suite=%+v requests=%v", got, sent)
	}
}
