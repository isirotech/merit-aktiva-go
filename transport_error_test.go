package merit

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"testing"
)

func assertRedactedTransport(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(err.Error(), "ApiId=") || strings.Contains(err.Error(), "signature=") {
		t.Fatalf("error leaks signed URL: %v", err)
	}
	if !errors.Is(err, ErrTransport) {
		t.Fatalf("expected ErrTransport, got %v", err)
	}
}

func TestSend_ConnectionRefusedIsRedactedTransportError(t *testing.T) {
	client, ts := newTestClientWithServer(t, func(w http.ResponseWriter, r *http.Request) {})
	ts.Close()

	_, err := client.GetUnitsOfMeasure()
	assertRedactedTransport(t, err)
	var netErr net.Error
	if !errors.As(err, &netErr) {
		t.Fatalf("expected net.Error to stay reachable, got %v", err)
	}
}

func TestSend_CancelledContextKeepsCause(t *testing.T) {
	client, _ := newTestClientWithServer(t, func(w http.ResponseWriter, r *http.Request) {})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := client.Call(ctx, "v2", "getunits", []byte(`{}`))
	assertRedactedTransport(t, err)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestSend_BodyReadFailureIsTransportError(t *testing.T) {
	client, _ := newTestClientWithServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte("short"))
	})

	_, err := client.GetUnitsOfMeasure()
	assertRedactedTransport(t, err)
}
