package connectors

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestInsertCalendarEvent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/calendars/primary/events" || r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"id":"ev1","htmlLink":"https://cal/ev1","start":{"dateTime":"2026-12-14T10:00:00Z"},"end":{"dateTime":"2026-12-14T11:00:00Z"}}`))
	}))
	defer server.Close()

	out, err := insertCalendarEvent(context.Background(), server.Client(), server.URL, "tok", map[string]any{"summary": "Meeting"})
	if err != nil {
		t.Fatal(err)
	}
	if out["event_id"] != "ev1" || out["end"] != "2026-12-14T11:00:00Z" {
		t.Fatalf("unexpected output %v", out)
	}
}

func TestInsertCalendarEventErrorStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()

	if _, err := insertCalendarEvent(context.Background(), server.Client(), server.URL, "tok", map[string]any{}); err == nil {
		t.Fatal("expected an error on 401")
	}
}
