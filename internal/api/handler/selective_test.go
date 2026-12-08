package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSelectiveAddress(t *testing.T) {
	for s, want := range map[string]bool{
		"":                    false,
		"192.0.2.7":           true,
		"2001:db8::1":         true,
		"192.0.2.0/24":        true,
		"10.0.0.0/16":         true,
		"10.0.0.0/15":         false,
		"0.0.0.0/0":           false,
		"::/0":                false,
		"2001:db8::/32":       true,
		"2001::/16":           false,
		"::ffff:0.0.0.0/96":   false,
		"::ffff:10.0.0.0/112": true,
		"not-a-cidr/8":        false,
	} {
		if got := selectiveAddress(s); got != want {
			t.Errorf("selectiveAddress(%q) = %v, want %v", s, got, want)
		}
	}
}

func TestConversationsWindowBounded(t *testing.T) {
	h := &Handler{FeatureFlowSearch: true}
	rec := httptest.NewRecorder()
	h.Conversations(rec, httptest.NewRequest(http.MethodGet,
		"/api/v1/conversations?from=2026-01-01T00:00:00Z&to=2026-01-08T00:00:00Z", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("7-day conversations = %d, want 400", rec.Code)
	}
}
