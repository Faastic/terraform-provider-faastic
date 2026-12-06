// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"context"
	"net/http"
	"strings"
)

// Server (VM) day-2 operations: /services/{id}/…

// Power sends start, stop, reboot or power_cycle (asynchronous).
func (c *Client) Power(ctx context.Context, id, action string) error {
	return c.Do(ctx, http.MethodPost, c.orgPath("services", id, "power"), nil, map[string]string{"action": action}, nil)
}

// VMStatus is GET /services/{id}/vm-status.
type VMStatus struct {
	Status string `json:"status"` // running | stopped | …
}

// GetVMStatus reads the live VM state.
func (c *Client) GetVMStatus(ctx context.Context, id string) (*VMStatus, error) {
	var out VMStatus
	if err := c.Do(ctx, http.MethodGet, c.orgPath("services", id, "vm-status"), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// IPv6 is GET/PUT /services/{id}/ipv6.
type IPv6 struct {
	Available bool   `json:"available"`
	Enabled   bool   `json:"enabled"`
	Subnet    string `json:"subnet"`
	Address   string `json:"address"`
}

// GetIPv6 reads the server's IPv6 subnet.
func (c *Client) GetIPv6(ctx context.Context, id string) (*IPv6, error) {
	var out IPv6
	if err := c.Do(ctx, http.MethodGet, c.orgPath("services", id, "ipv6"), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// EnableIPv6 assigns a subnet (applied on the next restart).
func (c *Client) EnableIPv6(ctx context.Context, id string) (*IPv6, error) {
	var out IPv6
	if err := c.Do(ctx, http.MethodPut, c.orgPath("services", id, "ipv6"), nil, map[string]any{}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DisableIPv6 returns the subnet.
func (c *Client) DisableIPv6(ctx context.Context, id string) error {
	return c.Do(ctx, http.MethodDelete, c.orgPath("services", id, "ipv6"), nil, nil, nil)
}

// ServerNetwork is GET /services/{id}/network: the static IPv4.
type ServerNetwork struct {
	Address string `json:"address"`
	Gateway string `json:"gateway"`
	PTR     string `json:"ptr"`
}

// GetServerNetwork reads the server's IPv4 and its PTR ({} while none is assigned).
func (c *Client) GetServerNetwork(ctx context.Context, id string) (*ServerNetwork, error) {
	var out ServerNetwork
	if err := c.Do(ctx, http.MethodGet, c.orgPath("services", id, "network"), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RequestReverseDNS asks for a PTR record. The platform records it at once
// (GET …/network shows it as ptr) and its team sets it through a support
// ticket: the reverse zones are delegated by the IP range holder, so there is
// no direct API (platform PR #136). The same name again is a no-op (200).
func (c *Client) RequestReverseDNS(ctx context.Context, id, ptr string) error {
	return c.Do(ctx, http.MethodPost, c.orgPath("services", id, "rdns"), nil, map[string]string{"ptr": ptr}, nil)
}

// SSHLogin is GET /services/{id}/ssh-keys.
type SSHLogin struct {
	Username   string `json:"username"`
	PublicKeys string `json:"publicKeys"` // one key per line
}

// Keys splits PublicKeys into keys.
func (l *SSHLogin) Keys() []string {
	var out []string
	for _, k := range strings.Split(l.PublicKeys, "\n") {
		if k = strings.TrimSpace(k); k != "" {
			out = append(out, k)
		}
	}
	return out
}

// GetSSHKeys reads the server's saved SSH keys.
func (c *Client) GetSSHKeys(ctx context.Context, id string) (*SSHLogin, error) {
	var out SSHLogin
	if err := c.Do(ctx, http.MethodGet, c.orgPath("services", id, "ssh-keys"), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SetSSHKeys replaces the server's saved SSH keys; they are installed on its
// next restart (asynchronous).
func (c *Client) SetSSHKeys(ctx context.Context, id string, keys []string) error {
	return c.Do(ctx, http.MethodPut, c.orgPath("services", id, "ssh-keys"), nil,
		map[string]any{"publicKeys": strings.Join(keys, "\n")}, nil)
}

// ServerCredentials is GET /services/{id}/credentials.
type ServerCredentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Note     string `json:"note"`
}

// GetServerCredentials reveals the server's initial login.
func (c *Client) GetServerCredentials(ctx context.Context, id string) (*ServerCredentials, error) {
	var out ServerCredentials
	if err := c.Do(ctx, http.MethodGet, c.orgPath("services", id, "credentials"), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
