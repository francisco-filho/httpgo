package template

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestExecutionMetadataNamesAreReservedExactly(t *testing.T) {
	c, err := New([]string{"getExecutionDate.suffix=child", "getExecutionID=other-case"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	file, err := (FileMetadata{}).WithExecutionStart(time.Date(2026, 11, 30, 9, 34, 56, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	s := c.NewFileSession(file)
	for _, name := range []string{ExecutionDate, ExecutionID} {
		if _, err := c.Render("{{" + name + "}}"); err == nil {
			t.Fatalf("initial context resolved %q without an execution", name)
		}
		var reserved *ReservedError
		if err := s.Publish([]Capture{{Name: name, Value: json.RawMessage(`"forbidden"`)}}); !errors.As(err, &reserved) {
			t.Fatalf("Publish(%s)=%v, want reserved name error", name, err)
		}
	}
	got, err := s.Render("{{getExecutionDate}}/{{getExecutionDate.suffix}}/{{getExecutionID}}")
	if err != nil || got.Value != "2026-11-30T09:34:56Z/child/other-case" {
		t.Fatalf("Render=%+v err=%v", got, err)
	}
}
