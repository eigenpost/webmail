package imap

import (
	"testing"

	"github.com/emersion/go-imap/v2"
)

func TestHasAttachment(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		bs   imap.BodyStructure
		want bool
	}{
		{
			name: "nil body structure (not fetched/unknown) is not an attachment",
			bs:   nil,
			want: false,
		},
		{
			name: "single text/plain part, no disposition, no filename",
			bs: &imap.BodyStructureSinglePart{
				Type:    "TEXT",
				Subtype: "PLAIN",
			},
			want: false,
		},
		{
			name: "multipart/mixed: text body + inline image (disposition inline, no filename) is not an attachment",
			bs: &imap.BodyStructureMultiPart{
				Subtype: "MIXED",
				Children: []imap.BodyStructure{
					&imap.BodyStructureSinglePart{Type: "TEXT", Subtype: "PLAIN"},
					&imap.BodyStructureSinglePart{
						Type:    "IMAGE",
						Subtype: "PNG",
						Extended: &imap.BodyStructureSinglePartExt{
							Disposition: &imap.BodyStructureDisposition{Value: "inline"},
						},
					},
				},
			},
			want: false,
		},
		{
			name: "multipart/mixed: text body + PDF with Content-Disposition: attachment",
			bs: &imap.BodyStructureMultiPart{
				Subtype: "MIXED",
				Children: []imap.BodyStructure{
					&imap.BodyStructureSinglePart{Type: "TEXT", Subtype: "PLAIN"},
					&imap.BodyStructureSinglePart{
						Type:    "APPLICATION",
						Subtype: "PDF",
						Extended: &imap.BodyStructureSinglePartExt{
							Disposition: &imap.BodyStructureDisposition{
								Value:  "attachment",
								Params: map[string]string{"filename": "invoice.pdf"},
							},
						},
					},
				},
			},
			want: true,
		},
		{
			name: "disposition value is case-insensitive (ATTACHMENT)",
			bs: &imap.BodyStructureSinglePart{
				Type:    "APPLICATION",
				Subtype: "ZIP",
				Extended: &imap.BodyStructureSinglePartExt{
					Disposition: &imap.BodyStructureDisposition{Value: "ATTACHMENT"},
				},
			},
			want: true,
		},
		{
			name: "no Content-Disposition header at all, but a non-text part with a Content-Type name param (mirrors frontend's isAttachment fallback)",
			bs: &imap.BodyStructureMultiPart{
				Subtype: "MIXED",
				Children: []imap.BodyStructure{
					&imap.BodyStructureSinglePart{Type: "TEXT", Subtype: "PLAIN"},
					&imap.BodyStructureSinglePart{
						Type:    "APPLICATION",
						Subtype: "OCTET-STREAM",
						Params:  map[string]string{"name": "data.bin"},
					},
				},
			},
			want: true,
		},
		{
			name: "text/* part with a filename is still not an attachment (matches frontend's typeMain !== 'text' guard)",
			bs: &imap.BodyStructureSinglePart{
				Type:    "TEXT",
				Subtype: "PLAIN",
				Params:  map[string]string{"name": "readme.txt"},
			},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := hasAttachment(tt.bs); got != tt.want {
				t.Errorf("hasAttachment() = %v, want %v", got, tt.want)
			}
		})
	}
}
