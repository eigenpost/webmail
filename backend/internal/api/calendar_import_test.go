package api

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/calendar"
)

func importRequest(t *testing.T, h http.Handler, target, field, file string) (int, map[string]any) {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile(field, "calendar.ics")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write([]byte(file)); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, target, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	out := map[string]any{}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("body %q: %v", rec.Body.String(), err)
	}
	return rec.Code, out
}

const importedFile = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Example//Export//EN\r\n" +
	"BEGIN:VEVENT\r\nUID:a@example.org\r\nDTSTAMP:20260101T000000Z\r\nDTSTART:20261207T090000Z\r\nDURATION:PT1H\r\nSUMMARY:Planning\r\nEND:VEVENT\r\n" +
	"END:VCALENDAR\r\n"

func TestCalendarImportExportRoutes(t *testing.T) {
	t.Parallel()
	_, h := calendarServer(t)
	code, body := calendarCall(t, h, http.MethodGet, calendarsURL, nil)
	if code != http.StatusOK || body["phoneSetup"] != true {
		t.Fatalf("%d %v", code, body)
	}
	cal := body["calendars"].([]any)[0].(map[string]any)
	base := calendarsURL + "/" + cal["id"].(string)

	code, out := importRequest(t, h, base+"/import", "file", importedFile)
	if code != http.StatusOK || out["added"] != float64(1) || len(out["failed"].([]any)) != 0 {
		t.Fatalf("import: %d %v", code, out)
	}
	if code, out := importRequest(t, h, base+"/import", "file", "<html></html>"); code != http.StatusBadRequest || out["error"] != "not_a_calendar" {
		t.Errorf("a web page: %d %v", code, out)
	}
	if code, out := importRequest(t, h, base+"/import", "other", importedFile); code != http.StatusBadRequest || out["error"] != "invalid_request" {
		t.Errorf("no file: %d %v", code, out)
	}
	big := strings.Replace(importedFile, "SUMMARY:Planning", "SUMMARY:"+strings.Repeat("a", calendar.MaxImportBytes), 1)
	if code, out := importRequest(t, h, base+"/import", "file", big); code != http.StatusRequestEntityTooLarge || out["error"] != "too_large" {
		t.Errorf("over 5 MB: %d %v", code, out)
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, base+"/export", nil))
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/calendar") ||
		rec.Header().Get("Content-Disposition") != `attachment; filename="Calendar.ics"` || !strings.Contains(rec.Body.String(), "SUMMARY:Planning") {
		t.Errorf("export: %d %v\n%s", rec.Code, rec.Header(), rec.Body.String())
	}
}
