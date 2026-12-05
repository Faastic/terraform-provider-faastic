// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"context"
	"net/http"
)

// Domains: /orgs/{org}/domains/{id}/…

// DomainInfo is the live registry view inside a domain's detail.
type DomainInfo struct {
	Status      string   `json:"status"`
	ExpiresAt   string   `json:"expiresAt"`
	NameServers []string `json:"nameServers"`
	Locked      *bool    `json:"locked"`
}

// Domain is GET /domains/{id}.
type Domain struct {
	ID                 string      `json:"id"`
	Domain             string      `json:"domain"`
	Status             string      `json:"status"`
	Registered         bool        `json:"registered"`
	ExpiresAt          string      `json:"expiresAt"`
	AutoRenew          bool        `json:"autoRenew"`
	HasSubscription    bool        `json:"hasSubscription"`
	DNSZoneID          string      `json:"dnsZoneId"`
	UsesOurNameservers bool        `json:"usesOurNameservers"`
	Info               *DomainInfo `json:"info"`
}

// GetDomain reads a domain service.
func (c *Client) GetDomain(ctx context.Context, id string) (*Domain, error) {
	var out Domain
	if err := c.Do(ctx, http.MethodGet, c.orgPath("domains", id), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SetNameservers is PUT /domains/{id}/nameservers (at least two).
func (c *Client) SetNameservers(ctx context.Context, id string, ns []string) error {
	return c.Do(ctx, http.MethodPut, c.orgPath("domains", id, "nameservers"), nil, map[string]any{"nameservers": ns}, nil)
}

// SetAutoRenew is PUT /domains/{id}/autorenew.
func (c *Client) SetAutoRenew(ctx context.Context, id string, on bool) error {
	return c.Do(ctx, http.MethodPut, c.orgPath("domains", id, "autorenew"), nil, map[string]bool{"on": on}, nil)
}

// SetDomainLock is PUT /domains/{id}/lock.
func (c *Client) SetDomainLock(ctx context.Context, id string, locked bool) error {
	return c.Do(ctx, http.MethodPut, c.orgPath("domains", id, "lock"), nil, map[string]bool{"locked": locked}, nil)
}

// SetDomainContact points registry roles (admin, tech, billing) at a saved
// contact. The owner cannot be changed with an API token.
func (c *Client) SetDomainContact(ctx context.Context, id string, roles []string, contactID string) error {
	return c.Do(ctx, http.MethodPut, c.orgPath("domains", id, "contacts"), nil,
		map[string]any{"roles": roles, "contactId": contactID}, nil)
}

// SetupFaasticDNS creates the domain's zone at Faastic and points its
// nameservers there.
func (c *Client) SetupFaasticDNS(ctx context.Context, id string) error {
	return c.Do(ctx, http.MethodPost, c.orgPath("domains", id, "setup-dns"), nil, map[string]bool{"switchNameservers": true}, nil)
}
