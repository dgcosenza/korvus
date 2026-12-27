package utils

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/dgcosenza/korvus/pkg/common"
)

const (
	slackEndpointURL     = "https://slack.com/api/chat.postMessage"
	maxSlackResponseSize = 1 << 20 // 1 MiB
)

var allowedSlackWebhookHosts = map[string]struct{}{
	"hooks.slack.com":     {},
	"hooks.slack-gov.com": {},
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func newHardenedSlackTransport() *http.Transport {
	if base, ok := http.DefaultTransport.(*http.Transport); ok && base != nil {
		cloned := base.Clone()
		if cloned.TLSClientConfig == nil {
			cloned.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
		} else if cloned.TLSClientConfig.MinVersion < tls.VersionTLS12 {
			cloned.TLSClientConfig.MinVersion = tls.VersionTLS12
		}
		return cloned
	}
	return &http.Transport{
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
	}
}

var (
	initialDefaultTransport = http.DefaultTransport
	hardenedSlackTransport  = newHardenedSlackTransport()
	client                  = &http.Client{
		Timeout: 30 * time.Second,
		Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			if http.DefaultTransport != nil && http.DefaultTransport != initialDefaultTransport {
				return http.DefaultTransport.RoundTrip(req)
			}
			return hardenedSlackTransport.RoundTrip(req)
		}),
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
)

// ValidateSlackWebhookURL enforces HTTPS and Slack webhook host allowlisting
// unless allowCustomHost is explicitly enabled.
func ValidateSlackWebhookURL(rawURL string, allowCustomHost bool) error {
	if strings.TrimSpace(rawURL) == "" {
		return errors.New("slack webhook URL must not be empty")
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("invalid slack webhook URL: %w", err)
	}
	if !strings.EqualFold(parsed.Scheme, "https") {
		return fmt.Errorf("slack webhook URL must use https scheme, got %q", parsed.Scheme)
	}
	if parsed.User != nil {
		return errors.New("slack webhook URL must not contain user credentials")
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "" {
		return errors.New("slack webhook URL must include a host")
	}
	if !allowCustomHost {
		if _, ok := allowedSlackWebhookHosts[host]; !ok {
			return fmt.Errorf("slack webhook host %q is not in allowlist (allowed: hooks.slack.com, hooks.slack-gov.com); pass --slack-allow-custom-webhook-host to override", host)
		}
	}
	return nil
}

type SendMessageToSlack interface {
	SendToSlack(opts common.Opts, outputBuffer string) error
}

type SendMessageToSlackContext interface {
	SendToSlackContext(ctx context.Context, opts common.Opts, outputBuffer string) error
}

type SlackPayload struct {
	Text    string `json:"text"`
	Channel string `json:"channel,omitempty"`
}

type SlackAPIResponse struct {
	Ok    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

type SlackMessage struct {
	HTTPClient *http.Client
}

func (sm SlackMessage) httpClient() *http.Client {
	if sm.HTTPClient != nil {
		return sm.HTTPClient
	}
	return client
}

func SendToSlack(sm SendMessageToSlack, opts common.Opts, outputBuffer string) error {
	return sm.SendToSlack(opts, outputBuffer)
}

func SendToSlackContext(ctx context.Context, sm SendMessageToSlack, opts common.Opts, outputBuffer string) error {
	if ctxSender, ok := sm.(SendMessageToSlackContext); ok {
		return ctxSender.SendToSlackContext(ctx, opts, outputBuffer)
	}
	return sm.SendToSlack(opts, outputBuffer)
}

func (sm SlackMessage) SendToSlack(opts common.Opts, outputBuffer string) error {
	return sm.SendToSlackContext(context.Background(), opts, outputBuffer)
}

func (sm SlackMessage) SendToSlackContext(ctx context.Context, opts common.Opts, outputBuffer string) error {
	if outputBuffer == "" {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	httpClient := sm.httpClient()

	if opts.WebhookURL != "" {
		if err := ValidateSlackWebhookURL(opts.WebhookURL, opts.SlackAllowCustomWebhookHost); err != nil {
			return err
		}

		slackPayload := SlackPayload{
			Text: outputBuffer,
		}
		payload, err := json.Marshal(slackPayload)
		if err != nil {
			return fmt.Errorf("failed to marshal payload: %w", err)
		}

		request, err := http.NewRequestWithContext(ctx, http.MethodPost, opts.WebhookURL, bytes.NewReader(payload))
		if err != nil {
			return err
		}
		request.Header.Set("Content-Type", "application/json")

		response, err := httpClient.Do(request)
		if err != nil {
			return err
		}
		defer func() {
			if err := response.Body.Close(); err != nil {
				fmt.Fprintf(os.Stderr, "failed to close response body: %v\n", err)
			}
		}()

		_, err = io.ReadAll(io.LimitReader(response.Body, maxSlackResponseSize))
		if err != nil {
			return fmt.Errorf("failed to read response body: %w", err)
		}

		if response.StatusCode != http.StatusOK {
			return fmt.Errorf("non-OK status code: %d", response.StatusCode)
		}

		return nil
	} else if opts.Channel != "" && opts.Token != "" {
		fmt.Fprintf(os.Stderr, "Sending message to Slack channel %s\n", opts.Channel)
		slackPayload := SlackPayload{
			Text:    outputBuffer,
			Channel: opts.Channel,
		}

		payload, err := json.Marshal(slackPayload)
		if err != nil {
			return fmt.Errorf("failed to marshal payload: %w", err)
		}

		request, err := http.NewRequestWithContext(ctx, http.MethodPost, slackEndpointURL, bytes.NewReader(payload))
		if err != nil {
			return err
		}
		request.Header.Set("Authorization", "Bearer "+opts.Token)
		request.Header.Set("Content-Type", "application/json")

		response, err := httpClient.Do(request)
		if err != nil {
			return err
		}
		defer func() {
			if err := response.Body.Close(); err != nil {
				fmt.Fprintf(os.Stderr, "failed to close response body: %v\n", err)
			}
		}()

		body, err := io.ReadAll(io.LimitReader(response.Body, maxSlackResponseSize))
		if err != nil {
			return fmt.Errorf("failed to read response body: %w", err)
		}

		if response.StatusCode != http.StatusOK {
			return fmt.Errorf("non-OK status code: %d, body: %s", response.StatusCode, string(body))
		}

		var slackResp SlackAPIResponse
		if err := json.Unmarshal(body, &slackResp); err != nil {
			return fmt.Errorf("failed to parse response: %w", err)
		}

		if !slackResp.Ok {
			return fmt.Errorf("API error: %s", slackResp.Error)
		}

		return nil
	}

	return errors.New("SlackOpts must contain either WebhookURL or Channel and Token")
}
