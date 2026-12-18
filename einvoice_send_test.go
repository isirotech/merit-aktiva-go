package merit

import (
	"errors"
	"net/http"
	"testing"
)

const noEInvCapability = `{"Message":"Vastaspoolel puudub e-arve võimekus."}`

func TestSendInvoiceAsEInv_400IsAPIErrorWithMeritMessage(t *testing.T) {
	client, _ := newTestClientWithServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v2/sendinvoiceaseinv" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(noEInvCapability))
	})

	ok, err := client.SendInvoiceAsEInv(SendInvoiceAsEInvQuery{ID: "x"})
	if ok {
		t.Fatal("a 400 must not be reported as sent")
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected *APIError, got %v", err)
	}
	if apiErr.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d", apiErr.StatusCode)
	}
	if got, want := apiErr.Message(), "Vastaspoolel puudub e-arve võimekus."; got != want {
		t.Fatalf("Message() = %q, want %q", got, want)
	}
}

func TestSendInvoiceAsEInv_200OKAndNoEInvAreSuccess(t *testing.T) {
	for _, body := range []string{"OK", "api-noeinv"} {
		client, _ := newTestClientWithServer(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(body))
		})
		ok, err := client.SendInvoiceAsEInv(SendInvoiceAsEInvQuery{ID: "x"})
		if err != nil || !ok {
			t.Fatalf("body %q: expected (true, nil), got (%v, %v)", body, ok, err)
		}
	}
}

func TestSendInvoiceAsEInv_500IsAPIError(t *testing.T) {
	client, _ := newTestClientWithServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("boom"))
	})
	ok, err := client.SendInvoiceAsEInv(SendInvoiceAsEInvQuery{ID: "x"})
	var apiErr *APIError
	if ok || !errors.As(err, &apiErr) || apiErr.StatusCode != 500 {
		t.Fatalf("expected (false, APIError 500), got (%v, %v)", ok, err)
	}
}

func TestAPIError_Message(t *testing.T) {
	cases := map[string]string{
		`{"Message":"Arve on juba saadetud."}`: "Arve on juba saadetud.",
		`plain text body`:                      "plain text body",
		`{"Other":"x"}`:                        `{"Other":"x"}`,
		``:                                     "",
	}
	for body, want := range cases {
		if got := (&APIError{Body: body}).Message(); got != want {
			t.Errorf("Body %q: Message() = %q, want %q", body, got, want)
		}
	}
}
