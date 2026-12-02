package runner

import (
	"slices"

	"capimgrosso.com/httpgo/internal/parser"
	"capimgrosso.com/httpgo/internal/template"
)

func isFilepath(name string) bool { return name == template.FilePath }

func expectedUsesFilepath(plan *parser.ExpectedTemplate) bool {
	return plan != nil && (slices.ContainsFunc(plan.References, func(ref template.Reference) bool {
		return isFilepath(ref.Name)
	}) || slices.ContainsFunc(plan.JSON.References, func(ref template.JSONReference) bool {
		return isFilepath(ref.Name)
	}))
}

// checkResponseFilepath runs only when no relative path is available. It reads
// validated plans, never resolving operands or moving response evaluation ahead
// of captures. Locations refer to the assertion or query in the original input.
func checkResponseFilepath(entry parser.Entry) *RenderError {
	fail := func(pos parser.Position) *RenderError {
		return &RenderError{Position: pos, Detail: template.FilepathUnavailable}
	}
	for _, capture := range entry.Captures {
		if capture.Path.HasReference(isFilepath) {
			return fail(capture.QueryPosition)
		}
	}
	for _, item := range entry.Assertions {
		switch {
		case item.JSON != nil:
			if item.JSON.Path.HasReference(isFilepath) {
				return fail(item.JSON.QueryPosition)
			}
			if expectedUsesFilepath(item.JSON.ExpectedTemplate) {
				return fail(item.JSON.Position)
			}
		case item.Header != nil:
			if expectedUsesFilepath(item.Header.ExpectedTemplate) {
				return fail(item.Header.Position)
			}
		case item.Body != nil:
			if expectedUsesFilepath(item.Body.ExpectedTemplate) {
				return fail(item.Body.Position)
			}
		case item.Regex != nil:
			if expectedUsesFilepath(item.Regex.ExpectedTemplate) {
				return fail(item.Regex.Position)
			}
		}
	}
	return nil
}
