package provider

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestRedactStringMasksTicket(t *testing.T) {
	in := "status 500: boom at endpoint: https://vsz.example.com:8443/wsg/api/public/v13_1/rkszones/z1/wlans?serviceTicket=ST-abc123-XYZ"
	got := redactString(in)
	if strings.Contains(got, "ST-abc123-XYZ") {
		t.Fatalf("ticket value leaked: %s", got)
	}
	if !strings.Contains(got, "serviceTicket=REDACTED") {
		t.Fatalf("expected redaction marker, got: %s", got)
	}
}

func TestRedactStringIsCaseInsensitiveAndBounded(t *testing.T) {
	in := "GET https://h/x?a=1&SERVICETICKET=secret&b=2 failed"
	got := redactString(in)
	if strings.Contains(got, "secret") {
		t.Fatalf("ticket value leaked: %s", got)
	}
	// Neighbouring query parameters must survive redaction.
	if !strings.Contains(got, "a=1") || !strings.Contains(got, "b=2") {
		t.Fatalf("unrelated query parameters were mangled: %s", got)
	}
}

func TestRedactStringNoTicketUnchanged(t *testing.T) {
	in := "http status 404"
	if got := redactString(in); got != in {
		t.Fatalf("string without ticket was modified: %s", got)
	}
}

func TestRedactedURLError(t *testing.T) {
	ue := &url.Error{
		Op:  "Get",
		URL: "https://vsz.example.com:8443/wsg/api/public/v13_1/rkszones?serviceTicket=ST-topsecret-1",
		Err: errors.New("context deadline exceeded"),
	}
	got := redacted(ue)
	if strings.Contains(got, "ST-topsecret-1") {
		t.Fatalf("ticket value leaked from url.Error: %s", got)
	}
	if !strings.Contains(got, "context deadline exceeded") {
		t.Fatalf("underlying cause lost: %s", got)
	}
}

func TestRedactedNilError(t *testing.T) {
	if got := redacted(nil); got != "" {
		t.Fatalf("expected empty string for nil error, got: %q", got)
	}
}

// TestRedactedRealTransportError exercises the actual net/http error path:
// a request to a closed port produces a *url.Error whose message embeds the
// full request URL, ticket included.
func TestRedactedRealTransportError(t *testing.T) {
	c := &http.Client{Timeout: 500 * time.Millisecond}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		"http://127.0.0.1:1/wsg/api/public/v13_1/rkszones?serviceTicket=ST-live-42", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Do(req)
	if err == nil {
		t.Skip("unexpectedly connected to 127.0.0.1:1; skipping")
	}
	got := redacted(err)
	if strings.Contains(got, "ST-live-42") {
		t.Fatalf("ticket value leaked from live transport error: %s", got)
	}
}
