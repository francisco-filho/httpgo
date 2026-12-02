package template

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestFileMetadataNamesAreReservedExactly(t *testing.T) {
	c, err := New([]string{"getFilename.suffix=child", "getFilePath=other-case"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := c.NewFileSession(FileMetadata{Filename: "criar"})
	for _, name := range []string{FileName, FilePath} {
		if _, err := New([]string{name + "=value"}, nil); err == nil {
			t.Fatalf("assignment accepted: %s", name)
		}
		batch := []Capture{{Name: name, Value: json.RawMessage(`"value"`)}}
		var reserved *ReservedError
		if _, err := s.Stage(batch); !errors.As(err, &reserved) || reserved.Index != 0 {
			t.Fatalf("Stage(%s) = %v, want reserved name", name, err)
		}
		if err := s.Publish(batch); !errors.As(err, &reserved) || reserved.Index != 0 {
			t.Fatalf("Publish(%s) = %v, want reserved name", name, err)
		}
	}
	got, err := s.Render("{{getFilename}}/{{getFilename.suffix}}/{{getFilePath}}")
	if err != nil || got.Value != "criar/child/other-case" {
		t.Fatalf("Render = %+v, %v", got, err)
	}
}
