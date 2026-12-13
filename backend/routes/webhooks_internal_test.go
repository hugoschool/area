package routes

import (
	"net/http"
	"testing"
)

func TestHeaderMapFiltersSensitiveHeaders(t *testing.T) {
	headers := http.Header{}
	headers.Set("Authorization", "Bearer secret")
	headers.Set("Cookie", "session=secret")
	headers.Set("X-Api-Key", "secret")
	headers.Set("X-Trace", "abc")

	out := headerMap(headers)
	for _, key := range []string{"Authorization", "Cookie", "X-Api-Key"} {
		if _, present := out[key]; present {
			t.Errorf("expected %q to be filtered", key)
		}
	}
	if out["X-Trace"] != "abc" {
		t.Errorf("expected safe header to be kept, got %v", out)
	}
}

func TestQueryMapFiltersSensitiveKeys(t *testing.T) {
	out := queryMap(map[string][]string{
		"token":        {"secret"},
		"access_token": {"secret"},
		"page":         {"2"},
	})
	for _, key := range []string{"token", "access_token"} {
		if _, present := out[key]; present {
			t.Errorf("expected %q to be filtered", key)
		}
	}
	if out["page"] != "2" {
		t.Errorf("expected safe query parameter to be kept, got %v", out)
	}
}
