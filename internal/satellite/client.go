package satellite

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// ClientConfig holds configuration for the satellite client.
type ClientConfig struct {
	HostURL    string
	Identity   *Identity
	Tier       string
	DeviceName string
}

// StreamEvent represents an event received from the satellite WebSocket stream.
type StreamEvent struct {
	Seq       int64                  `json:"seq"`
	Timestamp int64                  `json:"timestamp"`
	Type      string                 `json:"type"`
	Data      map[string]interface{} `json:"data"`
}

// Client handles pairing and streaming with the Cyberdeck host.
type Client struct {
	config     ClientConfig
	httpClient *http.Client
}

// ValidateHostURL validates the host URL scheme and format.
func ValidateHostURL(hostURL string, allowLegacyHTTP bool) error {
	u, err := url.Parse(hostURL)
	if err != nil {
		return fmt.Errorf("parse URL: %w", err)
	}

	if u.Scheme != "https" && u.Scheme != "http" {
		return fmt.Errorf("invalid URL scheme: %s", u.Scheme)
	}

	if u.Scheme == "http" && !allowLegacyHTTP {
		return fmt.Errorf("plaintext HTTP not allowed without --allow-legacy-http")
	}

	if u.Host == "" {
		return fmt.Errorf("URL missing host")
	}

	return nil
}

// NewClient creates a new satellite client.
func NewClient(config ClientConfig) *Client {
	return &Client{
		config: config,
		httpClient: &http.Client{
			Timeout: 10 * time.Second,
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{
					MinVersion: tls.VersionTLS12,
				},
			},
		},
	}
}

// Pair performs the pairing exchange with the host.
func (c *Client) Pair(ctx context.Context, pin string) (string, error) {
	reqBody := map[string]interface{}{
		"pin":         pin,
		"device_id":   c.config.Identity.DeviceID,
		"device_name": c.config.DeviceName,
		"pubkey":      c.config.Identity.PublicKeyBase64(),
		"client_tier": c.config.Tier,
	}

	data, err := json.Marshal(reqBody)
	if err != nil {
		return "", fmt.Errorf("marshal pairing request: %w", err)
	}

	pairURL := c.config.HostURL + "/api/v1/pairing/exchange"
	req, err := http.NewRequestWithContext(ctx, "POST", pairURL, bytes.NewReader(data))
	if err != nil {
		return "", fmt.Errorf("create pairing request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("pairing request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized {
		return "", fmt.Errorf("invalid pin")
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("pairing failed with status %d", resp.StatusCode)
	}

	var result struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", fmt.Errorf("decode pairing response: %w", err)
	}

	if result.Token == "" {
		return "", fmt.Errorf("empty token in pairing response")
	}

	return result.Token, nil
}

// Stream connects to the WebSocket endpoint and delivers events via the handler.
// Falls back to /api/v1/poll if WebSocket upgrade fails.
func (c *Client) Stream(ctx context.Context, token string, handler func(StreamEvent)) error {
	wsURL := strings.Replace(c.config.HostURL, "https://", "wss://", 1)
	wsURL = strings.Replace(wsURL, "http://", "ws://", 1)
	wsURL += "/api/v1/ws"

	// Try WebSocket first
	err := c.streamWS(ctx, wsURL, token, handler)
	if err == nil {
		return nil
	}

	// Fallback to polling
	return c.streamPoll(ctx, token, handler)
}

func (c *Client) streamWS(ctx context.Context, wsURL, token string, handler func(StreamEvent)) error {
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{
			"Authorization": []string{"Bearer " + token},
		},
	})
	if err != nil {
		return fmt.Errorf("websocket dial: %w", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "done")

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
			var ev StreamEvent
			err := wsjson.Read(ctx, conn, &ev)
			if err != nil {
				if websocket.CloseStatus(err) == websocket.StatusNormalClosure {
					return nil
				}
				return fmt.Errorf("websocket read: %w", err)
			}
			handler(ev)
		}
	}
}

func (c *Client) streamPoll(ctx context.Context, token string, handler func(StreamEvent)) error {
	pollURL := c.config.HostURL + "/api/v1/poll"

	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			req, err := http.NewRequestWithContext(ctx, "GET", pollURL, nil)
			if err != nil {
				continue
			}
			req.Header.Set("Authorization", "Bearer "+token)

			resp, err := c.httpClient.Do(req)
			if err != nil {
				continue
			}
			if resp.StatusCode == http.StatusUnauthorized {
				resp.Body.Close()
				return fmt.Errorf("unauthorized")
			}
			if resp.StatusCode != http.StatusOK {
				resp.Body.Close()
				continue
			}

			var ev StreamEvent
			if err := json.NewDecoder(resp.Body).Decode(&ev); err != nil {
				resp.Body.Close()
				continue
			}
			resp.Body.Close()

			handler(ev)
		}
	}
}
