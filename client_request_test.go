package merit

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

func noSleep(_ context.Context, _ time.Duration) error { return nil }

func TestPost_RetriesOn429ThenSucceeds(t *testing.T) {
	var calls int32
	client, _ := newTestClientWithServer(t, func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			w.Header().Set("Retry-After", "2")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte(`[]`))
	})
	var waited []time.Duration
	client.sleep = func(_ context.Context, d time.Duration) error { waited = append(waited, d); return nil }

	if _, err := client.GetUnitsOfMeasure(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if calls != 2 {
		t.Fatalf("expected 2 calls, got %d", calls)
	}
	if len(waited) != 1 || waited[0] != 2*time.Second {
		t.Fatalf("expected one 2s wait, got %v", waited)
	}
}

func TestPost_GivesUpAfterMaxRetries(t *testing.T) {
	var calls int32
	client, _ := newTestClientWithServer(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusTooManyRequests)
	})
	client.sleep = noSleep

	_, err := client.GetUnitsOfMeasure()
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected APIError 429, got %v", err)
	}
	if calls != maxRateLimitRetries+1 {
		t.Fatalf("expected %d calls, got %d", maxRateLimitRetries+1, calls)
	}
}

func TestPost_DoesNotRetryOn500(t *testing.T) {
	var calls int32
	client, _ := newTestClientWithServer(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusInternalServerError)
	})
	client.sleep = noSleep

	err := client.SetOfferStatus(SetOfferStatusQuery{ID: "x", NewStatus: OfferStatusSent})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 500 {
		t.Fatalf("expected APIError 500, got %v", err)
	}
	if calls != 1 {
		t.Fatalf("writes must not be retried on 5xx; got %d calls", calls)
	}
}

func TestPost_200WithNonJSONBodyIsAPIError(t *testing.T) {
	client, _ := newTestClientWithServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("System.NullReferenceException: Object reference not set\n   at Merit.Api.Offers.SetStatus()"))
	})

	err := client.SetOfferStatus(SetOfferStatusQuery{ID: "x", NewStatus: OfferStatusSent})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 200 {
		t.Fatalf("expected APIError with status 200, got %v", err)
	}
}

func TestPost_200WithEmptyBodyIsOK(t *testing.T) {
	client, _ := newTestClientWithServer(t, func(w http.ResponseWriter, r *http.Request) {})
	if err := client.SetOfferStatus(SetOfferStatusQuery{ID: "x", NewStatus: OfferStatusSent}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestCall_SendsRawBodyAndReturnsJSON(t *testing.T) {
	client, _ := newTestClientWithServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v2/getoffers" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if r.URL.Query().Get("signature") == "" || r.URL.Query().Get("ApiId") != "test-api-id" {
			t.Fatalf("missing signing params: %s", r.URL.RawQuery)
		}
		body, _ := io.ReadAll(r.Body)
		if string(body) != `{"PeriodStart":"20261201"}` {
			t.Fatalf("body was re-encoded: %s", body)
		}
		_, _ = w.Write([]byte(`{"a":1}`))
	})

	out, err := client.Call(context.Background(), "v2", "getoffers", []byte(`{"PeriodStart":"20261201"}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if string(out) != `{"a":1}` {
		t.Fatalf("unexpected response: %s", out)
	}
}

func TestCall_EmptyBodySendsEmptyObject(t *testing.T) {
	client, _ := newTestClientWithServer(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if string(body) != `{}` {
			t.Fatalf("expected {}, got %s", body)
		}
		_, _ = w.Write([]byte(`[]`))
	})
	if _, err := client.Call(context.Background(), "v1", "getunits", nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestCall_RejectsBadInput(t *testing.T) {
	client, _ := newTestClientWithServer(t, func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("no request expected, got %s", r.URL.Path)
	})
	cases := []struct{ version, endpoint, body string }{
		{"v3", "getoffers", `{}`},
		{"v2", "../secret", `{}`},
		{"v2", "", `{}`},
		{"v2", "getoffers", `{not json`},
	}
	for _, c := range cases {
		if _, err := client.Call(context.Background(), c.version, c.endpoint, []byte(c.body)); err == nil {
			t.Errorf("expected error for %+v", c)
		}
	}
}
