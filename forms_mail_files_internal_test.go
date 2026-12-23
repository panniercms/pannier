package pannier

import (
	"strings"
	"testing"
	"time"

	internalforms "github.com/panniercms/pannier/internal/forms"
	"github.com/panniercms/pannier/internal/store"
)

// A notification names a file field's files with their sizes, never the
// files, their IDs or a link to them, and leaves a sensitive file field
// out (ADR 0034, phase 4).
func TestEmailsNameFilesAndTheirSizes(t *testing.T) {
	d := &internalforms.Definition{Fields: []internalforms.Field{
		{Type: internalforms.TypeText, Name: "name", Label: "Name"},
		{Type: internalforms.TypeFile, Name: "cv", Label: "CV", MaxFiles: 2},
		{Type: internalforms.TypeFile, Name: "passport", Label: "Passport", Sensitive: true},
	}}
	const cv, photo, passport = "0193f2a0-0000-7000-8000-000000000001", "0193f2a0-0000-7000-8000-000000000002", "0193f2a0-0000-7000-8000-000000000003"
	sub := store.Submission{
		Data: map[string]any{"name": "Ada", "cv": []any{cv, photo}, "passport": []any{passport}},
		Files: []store.SubmissionFile{
			{ID: cv, Field: "cv", Name: "<b>cv</b>.pdf", Type: "application/pdf", Size: 120 << 10, CreatedAt: time.Now()},
			{ID: photo, Field: "cv", Name: "photo.jpg", Type: "image/jpeg", Size: 2 << 20},
			{ID: passport, Field: "passport", Name: "passport.pdf", Type: "application/pdf", Size: 10},
		},
	}
	w := func(key string, _ ...any) string { return key }
	answers := emailAnswers(d, sub, w)
	if len(answers) != 2 || answers[1].Label != "CV" || answers[1].Value != "<b>cv</b>.pdf (120 KB), photo.jpg (2 MB)" {
		t.Fatalf("answers: %+v", answers)
	}
	for _, a := range answers {
		if strings.Contains(a.Value, cv) || strings.Contains(a.Value, "passport") {
			t.Errorf("an answer holds an ID or the sensitive file: %+v", a)
		}
	}
	if got := submissionAnswer(d.Fields[1], store.Submission{Data: map[string]any{}}, "", "", w); got != "" {
		t.Errorf("a file field without files reads %q", got)
	}
}
