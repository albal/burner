package controller

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/albal/burner/internal/report"
)

// RetryPolicy is how long, and how often, the controller keeps trying to
// deliver a Report before giving up on it.
type RetryPolicy struct {
	Window         time.Duration // total time to keep trying one Report
	InitialBackoff time.Duration // delay before the first retry; doubles after each failure
	MaxBackoff     time.Duration // the delay never grows beyond this
}

// DefaultRetry is the spec's policy: retry with increasing delays for 10
// minutes.
var DefaultRetry = RetryPolicy{Window: 10 * time.Minute, InitialBackoff: 1 * time.Second, MaxBackoff: 30 * time.Second}

// sender delivers Report messages to a Collector over HTTP or HTTPS.
type sender struct {
	baseURL string
	client  *http.Client
	retry   RetryPolicy
	logf    func(format string, args ...any)
}

// newSender returns a sender for reportURL. With a CA certificate (PEM) it
// trusts only that CA for HTTPS; without one, plain HTTP is expected.
func newSender(reportURL string, caPEM []byte, retry RetryPolicy, logf func(string, ...any)) (*sender, error) {
	client := &http.Client{}
	if caPEM != nil {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(caPEM) {
			return nil, fmt.Errorf("report_ca holds no PEM certificate")
		}
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
		client.Transport = transport
	}
	return &sender{baseURL: reportURL, client: client, retry: retry, logf: logf}, nil
}

// deliver sends msg, retrying with increasing delays until it is accepted or
// the retry window has passed. It returns the last error if it gave up.
func (s *sender) deliver(ctx context.Context, msg report.Message) error {
	kind := msg.Header().Kind
	deadline := time.Now().Add(s.retry.Window)
	backoff := s.retry.InitialBackoff
	for attempt := 1; ; attempt++ {
		err := s.send(ctx, msg)
		if err == nil {
			if attempt > 1 {
				s.logf("delivered %s Report on attempt %d", kind, attempt)
			}
			return nil
		}
		remaining := time.Until(deadline)
		if remaining <= 0 || ctx.Err() != nil {
			return fmt.Errorf("gave up after %d attempt(s): %w", attempt, err)
		}
		wait := min(backoff, remaining)
		s.logf("delivering %s Report (attempt %d): %v; retrying in %v", kind, attempt, err, wait)
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return fmt.Errorf("gave up after %d attempt(s): %w", attempt, err)
		}
		backoff = min(backoff*2, s.retry.MaxBackoff)
	}
}

func (s *sender) String() string { return s.baseURL }

func (s *sender) heartbeat(ctx context.Context, hb report.Heartbeat) error { return s.send(ctx, hb) }

// send makes one delivery attempt.
func (s *sender) send(ctx context.Context, msg report.Message) error {
	body, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	url := strings.TrimSuffix(s.baseURL, "/") + report.Path
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		detail, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("collector answered %s: %s", resp.Status, bytes.TrimSpace(detail))
	}
	return nil
}
