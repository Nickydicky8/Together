// Package client talks to the Together server. The agent only ever makes outbound requests.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"together/agent/internal/model"
	"together/agent/internal/policy"
)

var ErrUnauthorized = errors.New("server rejected this device's token (was it removed by the administrator?)")

type Client struct {
	base  string
	token string
	http  *http.Client
}

func checkURL(raw string, insecureOK bool) (string, error) {
	u, err := url.Parse(strings.TrimRight(raw, "/"))
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("invalid server URL %q", raw)
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !insecureOK {
			return "", errors.New("refusing plain http:// — use https:// (e.g. `tailscale serve`) or pass --insecure-http knowingly")
		}
	default:
		return "", fmt.Errorf("unsupported URL scheme %q", u.Scheme)
	}
	return u.String(), nil
}

func New(server, token string, insecureOK bool) (*Client, error) {
	base, err := checkURL(server, insecureOK)
	if err != nil {
		return nil, err
	}
	return &Client{base: base, token: token, http: &http.Client{Timeout: 15 * time.Second}}, nil
}

func (c *Client) post(ctx context.Context, path string, in, out any, auth bool) error {
	b, _ := json.Marshal(in)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if auth {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusUnauthorized && auth {
		return ErrUnauthorized
	}
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(body, &e)
		if e.Error == "" {
			e.Error = resp.Status
		}
		return fmt.Errorf("server said: %s", e.Error)
	}
	return json.Unmarshal(body, out)
}

type SyncRequest struct {
	AgentVersion   string        `json:"agent_version"`
	Hostname       string        `json:"hostname"`
	ManagedUsers   []string      `json:"managed_users"`
	AppliedVersion int           `json:"applied_policy_version"`
	HandledLockSeq int           `json:"handled_lock_seq"`
	RecoveryActive bool          `json:"recovery_active"`
	AdminGranted   bool          `json:"admin_granted"`
	LiveViewState  string        `json:"live_view_state"`
	Events         []model.Event `json:"events"`
}

type SyncResponse struct {
	SyncInterval int           `json:"sync_interval"`
	Policy       policy.Policy `json:"policy"`
}

func (c *Client) Sync(ctx context.Context, r SyncRequest) (SyncResponse, error) {
	var out SyncResponse
	err := c.post(ctx, "/api/agent/sync", r, &out, true)
	return out, err
}

type EnrollRequest struct {
	Code         string   `json:"code"`
	Name         string   `json:"name"`
	Hostname     string   `json:"hostname"`
	ManagedUsers []string `json:"managed_users"`
	AgentVersion string   `json:"agent_version"`
}

type EnrollResponse struct {
	DeviceID     int           `json:"device_id"`
	Token        string        `json:"token"`
	SyncInterval int           `json:"sync_interval"`
	Policy       policy.Policy `json:"policy"`
}

func Enroll(ctx context.Context, server string, insecureOK bool, r EnrollRequest) (EnrollResponse, error) {
	c, err := New(server, "", insecureOK)
	if err != nil {
		return EnrollResponse{}, err
	}
	var out EnrollResponse
	err = c.post(ctx, "/api/agent/enroll", r, &out, false)
	return out, err
}
