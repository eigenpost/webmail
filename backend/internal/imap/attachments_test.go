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

// A part with no Content-Type is text/plain (RFC 2045), though some servers
// (mox) report it with an empty type. Microsoft's DMARC reports open their
// multipart/alternative with an empty one: it isn't an attachment, and the
// HTML is the body since the plain text has nothing in it.
func TestClassifyParts_UntypedEmptyAlternative(t *testing.T) {
	t.Parallel()
	report := &imap.BodyStructureMultiPart{
		Subtype: "MIXED",
		Children: []imap.BodyStructure{
			&imap.BodyStructureMultiPart{
				Subtype: "RELATED",
				Children: []imap.BodyStructure{
					&imap.BodyStructureMultiPart{
						Subtype: "ALTERNATIVE",
						Children: []imap.BodyStructure{
							&imap.BodyStructureSinglePart{Type: "", Subtype: "", Size: 0},
							&imap.BodyStructureSinglePart{Type: "TEXT", Subtype: "HTML", Size: 1220},
						},
					},
				},
			},
			&imap.BodyStructureSinglePart{
				Type:    "APPLICATION",
				Subtype: "GZIP",
				Size:    780,
				Extended: &imap.BodyStructureSinglePartExt{
					Disposition: &imap.BodyStructureDisposition{Value: "attachment"},
				},
			},
		},
	}

	parts, text, html := classifyParts(report)
	if text != "" || html != "1.1.2" {
		t.Fatalf("bodies = text %q, html %q; want no text and html 1.1.2", text, html)
	}
	roles := map[string]PartRole{}
	for _, p := range parts {
		roles[p.path] = p.role
	}
	want := map[string]PartRole{"1.1.1": PartRoleText, "1.1.2": PartRoleHTML, "2": PartRoleAttachment}
	for path, role := range want {
		if roles[path] != role {
			t.Errorf("part %s: role %q, want %q", path, roles[path], role)
		}
	}
	if got := parts[0].describe().Type; got != "text/plain" {
		t.Errorf("untyped part described as %q, want text/plain", got)
	}
	// The fetched structure itself is left as the server sent it.
	untyped := report.Children[0].(*imap.BodyStructureMultiPart).Children[0].(*imap.BodyStructureMultiPart).Children[0].(*imap.BodyStructureSinglePart)
	if untyped.Type != "" {
		t.Errorf("fetched structure changed: type %q", untyped.Type)
	}

	// A plain-text alternative with something in it is still the text body.
	withText := &imap.BodyStructureMultiPart{
		Subtype: "ALTERNATIVE",
		Children: []imap.BodyStructure{
			&imap.BodyStructureSinglePart{Type: "", Subtype: "", Size: 12},
			&imap.BodyStructureSinglePart{Type: "TEXT", Subtype: "HTML", Size: 40},
		},
	}
	if _, text, html := classifyParts(withText); text != "1" || html != "2" {
		t.Errorf("bodies = text %q, html %q; want 1 and 2", text, html)
	}
}
