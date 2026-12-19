package merit

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	stdjson "encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-json-experiment/json"
	"go.uber.org/zap"
)

type API_HOST string

const (
	API_HOST_EST API_HOST = "aktiva.merit.ee"
	API_HOST_FIN API_HOST = "aktiva.meritaktiva.fi"
	apiPath      string   = "api/"
)

// ErrTransport marks failures to complete a request/response exchange with Merit
// (network, DNS, timeout, cancellation, truncated body). The outcome of the call
// is unknown. Transport errors never contain the signed request URL.
var ErrTransport = errors.New("merit transport error")

type Client struct {
	apiID      string
	apiKey     string
	apiHost    API_HOST
	logger     *zap.Logger
	httpClient *http.Client
	sleep      func(ctx context.Context, d time.Duration) error
}

func NewClient(apiID, apiKey string, apiHost API_HOST, logger *zap.Logger) *Client {
	if logger == nil {
		logger = zap.NewNop()
	}
	return &Client{
		apiID:      apiID,
		apiKey:     apiKey,
		apiHost:    apiHost,
		logger:     logger,
		httpClient: &http.Client{Timeout: 60 * time.Second},
		sleep:      sleepCtx,
	}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Generate a signature for the payload
func (c *Client) signature(timestamp string, payload []byte) string {
	mac := hmac.New(sha256.New, []byte(c.apiKey))
	mac.Write([]byte(c.apiID))
	mac.Write([]byte(timestamp))
	mac.Write(payload)

	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// APIError is a Merit response that is not a usable success: a non-200 status,
// or a 200 whose body is not JSON (Merit returns .NET stack traces this way).
type APIError struct {
	Endpoint   string
	StatusCode int
	Body       string
}

func (e *APIError) Error() string {
	body := e.Body
	if len(body) > 500 {
		body = body[:500] + "…"
	}
	return fmt.Sprintf("merit %s: status code %d: %s", e.Endpoint, e.StatusCode, body)
}

// Message returns Merit's human-readable reason: the "Message" field of a JSON
// error body such as {"Message":"..."}, or the raw body when there is none.
func (e *APIError) Message() string {
	var parsed struct {
		Message string `json:"Message"`
	}
	if err := stdjson.Unmarshal([]byte(e.Body), &parsed); err == nil && parsed.Message != "" {
		return parsed.Message
	}
	return e.Body
}

const (
	maxRateLimitRetries = 3
	defaultRetryAfter   = time.Second
	maxRetryAfter       = 30 * time.Second
)

// do signs and sends one request, retrying only on 429 (Merit did not process it).
// 5xx is never retried: the request may have been applied.
func (c *Client) do(ctx context.Context, path string, payload []byte) (int, []byte, error) {
	for attempt := 0; ; attempt++ {
		status, body, header, err := c.send(ctx, path, payload)
		if err != nil {
			return 0, nil, err
		}
		if status != http.StatusTooManyRequests || attempt >= maxRateLimitRetries {
			return status, body, nil
		}
		if err := c.sleep(ctx, retryAfter(header.Get("Retry-After"))); err != nil {
			return 0, nil, err
		}
	}
}

func retryAfter(v string) time.Duration {
	secs, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || secs <= 0 {
		return defaultRetryAfter
	}
	d := time.Duration(secs) * time.Second
	if d > maxRetryAfter {
		return maxRetryAfter
	}
	return d
}

// send performs a single signed request. The timestamp is fresh per attempt.
func (c *Client) send(ctx context.Context, path string, payload []byte) (int, []byte, http.Header, error) {
	timestamp := time.Now().UTC().Format("20060102150405")
	v := url.Values{}
	v.Set("ApiId", c.apiID)
	v.Set("timestamp", timestamp)
	v.Set("signature", c.signature(timestamp, payload))

	perform := url.URL{
		Scheme:   "https",
		Host:     string(c.apiHost),
		Path:     apiPath + path,
		RawQuery: v.Encode(),
	}
	c.logger.Sugar().Debugf("POST %s body=%s", perform.Path, string(payload))

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, perform.String(), bytes.NewReader(payload))
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	httpClient := c.httpClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 60 * time.Second}
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		// *url.Error embeds the signed URL (ApiId, timestamp, signature); drop it.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = fmt.Errorf("%s: %w", urlErr.Op, urlErr.Err)
		}
		return 0, nil, nil, fmt.Errorf("%w: merit %s: %w", ErrTransport, path, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, nil, nil, fmt.Errorf("%w: merit %s: reading response: %w", ErrTransport, path, err)
	}
	c.logger.Sugar().Debugf("status=%d body=%s", resp.StatusCode, string(body))
	return resp.StatusCode, body, resp.Header, nil
}

// callJSON sends payload and returns the trimmed JSON body, or *APIError.
func (c *Client) callJSON(ctx context.Context, path string, payload []byte) ([]byte, error) {
	status, body, err := c.do(ctx, path, payload)
	if err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(body)
	if status != http.StatusOK {
		return nil, &APIError{Endpoint: path, StatusCode: status, Body: string(trimmed)}
	}
	if len(trimmed) > 0 && !stdjson.Valid(trimmed) {
		return nil, &APIError{Endpoint: path, StatusCode: status, Body: string(trimmed)}
	}
	return trimmed, nil
}

func (c *Client) post(endpoint apiEndpoint, payload interface{}, dest interface{}) error {
	jsonPayload, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	body, err := c.callJSON(context.Background(), string(endpoint), jsonPayload)
	if err != nil {
		return err
	}
	if dest != nil && len(body) > 0 {
		return json.Unmarshal(body, dest)
	}
	return nil
}

// postRaw returns status and body without JSON checks, for endpoints that answer
// with plain strings ("OK", "api-noeinv"). Errors only on transport failure.
func (c *Client) postRaw(endpoint apiEndpoint, payload interface{}) (int, []byte, error) {
	jsonPayload, err := json.Marshal(payload)
	if err != nil {
		return 0, nil, err
	}
	return c.do(context.Background(), string(endpoint), jsonPayload)
}

var callEndpointPattern = regexp.MustCompile(`^[A-Za-z0-9]+(/[A-Za-z0-9-]+)*$`)

// Call sends an already-encoded JSON body to api/<version>/<endpoint> unchanged
// (the signature covers these exact bytes) and returns the raw JSON response.
func (c *Client) Call(ctx context.Context, version, endpoint string, body []byte) ([]byte, error) {
	if version != "v1" && version != "v2" {
		return nil, fmt.Errorf("merit call: version must be v1 or v2, got %q", version)
	}
	if !callEndpointPattern.MatchString(endpoint) {
		return nil, fmt.Errorf("merit call: invalid endpoint %q", endpoint)
	}
	body = bytes.TrimSpace(body)
	if len(body) == 0 {
		body = []byte(`{}`)
	}
	if !stdjson.Valid(body) {
		return nil, fmt.Errorf("merit call: body is not valid JSON")
	}
	return c.callJSON(ctx, version+"/"+endpoint, body)
}
