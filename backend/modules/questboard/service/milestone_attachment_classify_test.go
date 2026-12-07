package service

import (
	"errors"
	"techguild-backend/apperrors"
	"techguild-backend/utils"
	"testing"
)

func TestClassifyAttachment(t *testing.T) {
	tests := []struct {
		name     string
		filename string
		size     int64
		want     string
		wantErr  error
	}{
		{"pdf", "brief.pdf", 1024, "pdf", nil},
		{"uppercase pdf", "BRIEF.PDF", 1024, "pdf", nil},
		{"png", "shot.png", 1024, "image", nil},
		{"jpeg", "shot.JPEG", 1024, "image", nil},
		{"empty file", "brief.pdf", 0, "", apperrors.ErrAttachmentTooLarge},
		{"too large", "brief.pdf", utils.MaxUploadBytes + 1, "", apperrors.ErrAttachmentTooLarge},
		{"rejected type", "notes.txt", 1024, "", apperrors.ErrAttachmentTypeNotAllow},
		{"no extension", "notes", 1024, "", apperrors.ErrAttachmentTypeNotAllow},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := classifyAttachment(tc.filename, tc.size)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if got != tc.want {
				t.Fatalf("type = %q, want %q", got, tc.want)
			}
		})
	}
}
