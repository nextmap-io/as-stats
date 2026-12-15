package middleware

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestConcurrencyBoundsInFlightRequests(t *testing.T) {
	release := make(chan struct{})
	var mu sync.Mutex
	running, peak := 0, 0
	h := Concurrency(2, 50*time.Millisecond)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		running++
		if running > peak {
			peak = running
		}
		mu.Unlock()
		<-release
		mu.Lock()
		running--
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))

	codes := make(chan int, 3)
	for i := 0; i < 2; i++ {
		go func() {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
			codes <- rec.Code
		}()
	}
	// Let both take their slot.
	deadline := time.Now().Add(time.Second)
	for {
		mu.Lock()
		r := running
		mu.Unlock()
		if r == 2 || time.Now().After(deadline) {
			break
		}
		time.Sleep(time.Millisecond)
	}

	// A third one waits, then gets 503.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("third request = %d, want 503 with Retry-After", rec.Code)
	}

	close(release)
	for i := 0; i < 2; i++ {
		if c := <-codes; c != http.StatusOK {
			t.Errorf("slot holder = %d", c)
		}
	}
	if peak != 2 {
		t.Errorf("peak concurrency = %d, want 2", peak)
	}

	// Slots are released: a new request goes through.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Errorf("after release = %d", rec.Code)
	}
}

func TestConcurrencyZeroIsUnlimited(t *testing.T) {
	called := false
	h := Concurrency(0, time.Millisecond)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	if !called {
		t.Fatal("handler not called")
	}
}

func TestQueryLimitSettingsSpillBeforeTheCap(t *testing.T) {
	s := queryLimitSettings(1 << 30)
	if s["max_memory_usage"] != uint64(1<<30) {
		t.Errorf("max_memory_usage = %v", s["max_memory_usage"])
	}
	for _, k := range []string{"max_bytes_before_external_group_by", "max_bytes_before_external_sort"} {
		if s[k] != uint64(1<<29) {
			t.Errorf("%s = %v, want half the cap", k, s[k])
		}
	}
}
