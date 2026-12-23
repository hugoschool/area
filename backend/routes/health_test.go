package routes_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHealthHandlerReturnsOK(t *testing.T) {
	setup(t)
	r := newRouter()

	w := doRequest(r, http.MethodGet, "/health", "", nil)

	if w.Code != http.StatusOK {
		t.Fatalf("health: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	var res struct {
		Status   string `json:"status"`
		Database string `json:"database"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatalf("health: invalid response body %q: %v", w.Body.String(), err)
	}
	if res.Status != "ok" || res.Database != "ok" {
		t.Errorf("health: expected status ok and database ok, got %+v", res)
	}
}

func TestHealthHandlerReturnsUnavailable(t *testing.T) {
	setup(t)
	r := newRouter()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodGet, "/health", nil).WithContext(ctx)
	w := httptest.NewRecorder()

	r.ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("health: expected %d, got %d: %s", http.StatusServiceUnavailable, w.Code, w.Body.String())
	}
	var res struct {
		Status   string `json:"status"`
		Database string `json:"database"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatalf("health: invalid response body %q: %v", w.Body.String(), err)
	}
	if res.Status != "error" || res.Database != "error" {
		t.Errorf("health: expected status error and database error, got %+v", res)
	}
}
