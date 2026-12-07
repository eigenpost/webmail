package api

import (
	"bytes"
	"errors"
	"io"
	"mime"
	"net/http"

	"github.com/eigenpost/webmail/backend/internal/calendar"
	"github.com/emersion/go-ical"
)

// importOverhead is room in an import's request for the multipart framing around the file.
const importOverhead = 64 << 10

func writeTooLarge(w http.ResponseWriter) {
	writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "too_large", "message": "The file is over 5 MB"})
}

// readImportFile reads the request's file part, at most calendar.MaxImportBytes, having
// answered the request itself when it can't.
func readImportFile(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, calendar.MaxImportBytes+importOverhead)
	reader, err := r.MultipartReader()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "field": "file", "message": "a multipart/form-data body with file is needed"})
		return nil, false
	}
	for {
		part, err := reader.NextPart()
		var tooLarge *http.MaxBytesError
		switch {
		case errors.As(err, &tooLarge):
			writeTooLarge(w)
			return nil, false
		case errors.Is(err, io.EOF):
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "field": "file", "message": "file is required"})
			return nil, false
		case err != nil:
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "field": "file", "message": "the body doesn't read as multipart/form-data"})
			return nil, false
		}
		if part.FormName() != "file" {
			if err := part.Close(); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "field": "file", "message": "the body doesn't read as multipart/form-data"})
				return nil, false
			}
			continue
		}
		body, err := io.ReadAll(io.LimitReader(part, calendar.MaxImportBytes+1))
		switch {
		case errors.As(err, &tooLarge), err == nil && len(body) > calendar.MaxImportBytes:
			writeTooLarge(w)
			return nil, false
		case err != nil:
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "field": "file", "message": "the file doesn't read"})
			return nil, false
		}
		return body, true
	}
}

// importCalendar implements POST .../calendars/{calendarID}/import.
func (h calendarHandlers) importCalendar(w http.ResponseWriter, r *http.Request) {
	body, ok := readImportFile(w, r)
	if !ok {
		return
	}
	cal, err := calendar.ReadImport(body)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	c, ok := h.client(w, r)
	if !ok {
		return
	}
	result, err := c.Import(r.Context(), r.PathValue("calendarID"), cal)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// exportCalendar implements GET .../calendars/{calendarID}/export.
func (h calendarHandlers) exportCalendar(w http.ResponseWriter, r *http.Request) {
	c, ok := h.client(w, r)
	if !ok {
		return
	}
	cal, file, err := c.Export(r.Context(), r.PathValue("calendarID"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	// Written whole before the answer starts, so a failure is still answered as one.
	var out bytes.Buffer
	if err := ical.NewEncoder(&out).Encode(file); err != nil {
		writeInternalError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
	w.Header().Set("Content-Disposition", exportDisposition(calendar.ExportName(cal)))
	w.WriteHeader(http.StatusOK)
	if _, err := out.WriteTo(w); err != nil {
		logMailError(r, "export_write", err)
	}
}

// exportDisposition names the downloaded file: quoted as is when it is plain ASCII (ExportName
// leaves no quote or backslash in it), else in RFC 2231's form, which keeps other scripts.
func exportDisposition(name string) string {
	for _, r := range name {
		if r < 0x20 || r > 0x7e {
			return mime.FormatMediaType("attachment", map[string]string{"filename": name})
		}
	}
	return `attachment; filename="` + name + `"`
}
