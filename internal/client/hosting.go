// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"context"
	"net/http"
)

// Shared hosting: POST /orgs/{org}/hosting/order and
// /orgs/{org}/services/{id}/hosting/… (platform routes/service-hosting.ts).

// HostingOrderInput is the body of POST /hosting/order. Terraform always
// orders for an existing domain (register domains with faastic_domain).
type HostingOrderInput struct {
	AcceptTerms bool   `json:"acceptTerms"`
	PayWith     string `json:"payWith"`
	ProductID   string `json:"productId,omitempty"`
	ProductSlug string `json:"productSlug,omitempty"`
	ProjectID   string `json:"projectId,omitempty"`
	Period      string `json:"period"`
	DomainMode  string `json:"domainMode"`
	Domain      string `json:"domain"`
	Label       string `json:"label,omitempty"`
}

func (c *Client) OrderHosting(ctx context.Context, key string, in HostingOrderInput) (*OrderResult, error) {
	var out OrderResult
	if err := c.do(ctx, http.MethodPost, c.orgPath("hosting", "order"), nil, in, &out, requestOpts{idemKey: key}); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) hostingPath(id string, rest ...string) string {
	return c.orgPath(append([]string{"services", id, "hosting"}, rest...)...)
}

// HostingOverview is the part of GET …/hosting/overview the provider uses.
type HostingOverview struct {
	User    string `json:"user"`
	Domain  string `json:"domain"`
	Package string `json:"package"`
	Contact string `json:"contact"`
}

func (c *Client) GetHostingOverview(ctx context.Context, id string) (*HostingOverview, error) {
	var out HostingOverview
	if err := c.Do(ctx, http.MethodGet, c.hostingPath(id, "overview"), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// HostingWebsite is a web domain.
type HostingWebsite struct {
	Domain        string   `json:"domain"`
	IP            string   `json:"ip"`
	Aliases       []string `json:"aliases"`
	DocumentRoot  string   `json:"documentRoot"`
	PHP           *string  `json:"php"`
	ProxyTemplate string   `json:"proxyTemplate"`
	SSL           struct {
		Enabled     bool `json:"enabled"`
		LetsEncrypt bool `json:"letsEncrypt"`
		Force       bool `json:"force"`
		HSTS        bool `json:"hsts"`
	} `json:"ssl"`
	Suspended bool `json:"suspended"`
}

func (c *Client) GetHostingWebsite(ctx context.Context, id, domain string) (*HostingWebsite, error) {
	var out HostingWebsite
	if err := c.Do(ctx, http.MethodGet, c.hostingPath(id, "web", domain), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) AddHostingWebsite(ctx context.Context, id, domain string, aliases []string, php string) (*HostingWebsite, error) {
	body := map[string]any{"domain": domain}
	if len(aliases) > 0 {
		body["aliases"] = aliases
	}
	if php != "" {
		body["php"] = php
	}
	var out HostingWebsite
	return &out, c.Do(ctx, http.MethodPost, c.hostingPath(id, "web"), nil, body, &out)
}

// PatchHostingWebsite sends the settings to change (php, proxyTemplate,
// forceSsl, hsts).
func (c *Client) PatchHostingWebsite(ctx context.Context, id, domain string, patch map[string]any) error {
	return c.Do(ctx, http.MethodPatch, c.hostingPath(id, "web", domain), nil, patch, nil)
}

func (c *Client) DeleteHostingWebsite(ctx context.Context, id, domain string) error {
	return c.Do(ctx, http.MethodDelete, c.hostingPath(id, "web", domain), nil, nil, nil)
}

func (c *Client) AddHostingWebsiteAlias(ctx context.Context, id, domain, alias string) error {
	return c.Do(ctx, http.MethodPost, c.hostingPath(id, "web", domain, "aliases"), nil, map[string]string{"alias": alias}, nil)
}

func (c *Client) DeleteHostingWebsiteAlias(ctx context.Context, id, domain, alias string) error {
	return c.Do(ctx, http.MethodDelete, c.hostingPath(id, "web", domain, "aliases", alias), nil, nil, nil)
}

// SetHostingWebsiteLetsEncrypt requests (on) or removes (off) the site's certificate.
func (c *Client) SetHostingWebsiteLetsEncrypt(ctx context.Context, id, domain string, on bool) error {
	if on {
		return c.Do(ctx, http.MethodPost, c.hostingPath(id, "web", domain, "ssl", "letsencrypt"), nil, map[string]any{}, nil)
	}
	return c.Do(ctx, http.MethodDelete, c.hostingPath(id, "web", domain, "ssl"), nil, nil, nil)
}

// HostingMailDomain is a mail domain.
type HostingMailDomain struct {
	Domain     string  `json:"domain"`
	Antispam   bool    `json:"antispam"`
	Antivirus  bool    `json:"antivirus"`
	DKIM       bool    `json:"dkim"`
	RejectSpam bool    `json:"rejectSpam"`
	Catchall   *string `json:"catchall"`
	RateLimit  *int64  `json:"rateLimit"`
	Suspended  bool    `json:"suspended"`
}

func (c *Client) GetHostingMailDomain(ctx context.Context, id, domain string) (*HostingMailDomain, error) {
	var out HostingMailDomain
	if err := c.Do(ctx, http.MethodGet, c.hostingPath(id, "mail", domain), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) AddHostingMailDomain(ctx context.Context, id string, body map[string]any) error {
	return c.Do(ctx, http.MethodPost, c.hostingPath(id, "mail"), nil, body, nil)
}

func (c *Client) PatchHostingMailDomain(ctx context.Context, id, domain string, patch map[string]any) error {
	return c.Do(ctx, http.MethodPatch, c.hostingPath(id, "mail", domain), nil, patch, nil)
}

func (c *Client) DeleteHostingMailDomain(ctx context.Context, id, domain string) error {
	return c.Do(ctx, http.MethodDelete, c.hostingPath(id, "mail", domain), nil, nil, nil)
}

// DNSRecordHint is a record a mail domain needs.
type DNSRecordHint struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Value string `json:"value"`
}

func (c *Client) GetHostingMailDNS(ctx context.Context, id, domain string) ([]DNSRecordHint, error) {
	var out struct {
		Records []DNSRecordHint `json:"records"`
	}
	return out.Records, c.Do(ctx, http.MethodGet, c.hostingPath(id, "mail", domain, "dns"), nil, nil, &out)
}

// HostingMailbox is a mailbox.
type HostingMailbox struct {
	Account          string   `json:"account"`
	Address          string   `json:"address"`
	Aliases          []string `json:"aliases"`
	Forwards         []string `json:"forwards"`
	ForwardOnly      bool     `json:"forwardOnly"`
	QuotaMb          *int64   `json:"quotaMb"`
	Suspended        bool     `json:"suspended"`
	AutoreplyMessage *string  `json:"autoreplyMessage"`
}

func (c *Client) GetHostingMailbox(ctx context.Context, id, domain, account string) (*HostingMailbox, error) {
	var out HostingMailbox
	if err := c.Do(ctx, http.MethodGet, c.hostingPath(id, "mail", domain, "accounts", account), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) AddHostingMailbox(ctx context.Context, id, domain string, body map[string]any) error {
	return c.Do(ctx, http.MethodPost, c.hostingPath(id, "mail", domain, "accounts"), nil, body, nil)
}

// PatchHostingMailbox changes password, quotaMb or forwardOnly.
func (c *Client) PatchHostingMailbox(ctx context.Context, id, domain, account string, patch map[string]any) error {
	return c.Do(ctx, http.MethodPatch, c.hostingPath(id, "mail", domain, "accounts", account), nil, patch, nil)
}

func (c *Client) DeleteHostingMailbox(ctx context.Context, id, domain, account string) error {
	return c.Do(ctx, http.MethodDelete, c.hostingPath(id, "mail", domain, "accounts", account), nil, nil, nil)
}

func (c *Client) AddHostingMailboxForward(ctx context.Context, id, domain, account, to string) error {
	return c.Do(ctx, http.MethodPost, c.hostingPath(id, "mail", domain, "accounts", account, "forwards"), nil, map[string]string{"to": to}, nil)
}

func (c *Client) DeleteHostingMailboxForward(ctx context.Context, id, domain, account, to string) error {
	return c.Do(ctx, http.MethodDelete, c.hostingPath(id, "mail", domain, "accounts", account, "forwards", to), nil, nil, nil)
}

// SetHostingAutoreply sets the out-of-office text; "" switches it off.
func (c *Client) SetHostingAutoreply(ctx context.Context, id, domain, account, message string) error {
	var m *string
	if message != "" {
		m = &message
	}
	return c.Do(ctx, http.MethodPut, c.hostingPath(id, "mail", domain, "accounts", account, "autoreply"), nil, map[string]*string{"message": m}, nil)
}

// HostingDatabase is a MySQL or PostgreSQL database of the account.
type HostingDatabase struct {
	Name      string `json:"name"`
	User      string `json:"user"`
	Type      string `json:"type"`
	Host      string `json:"host"`
	Suspended bool   `json:"suspended"`
}

func (c *Client) ListHostingDatabases(ctx context.Context, id string) ([]HostingDatabase, string, error) {
	var out struct {
		Items  []HostingDatabase `json:"items"`
		Prefix string            `json:"prefix"`
	}
	return out.Items, out.Prefix, c.Do(ctx, http.MethodGet, c.hostingPath(id, "databases"), nil, nil, &out)
}

func (c *Client) AddHostingDatabase(ctx context.Context, id string, body map[string]any) (*HostingDatabase, error) {
	var out HostingDatabase
	return &out, c.Do(ctx, http.MethodPost, c.hostingPath(id, "databases"), nil, body, &out)
}

func (c *Client) PatchHostingDatabase(ctx context.Context, id, name string, patch map[string]any) error {
	return c.Do(ctx, http.MethodPatch, c.hostingPath(id, "databases", name), nil, patch, nil)
}

func (c *Client) DeleteHostingDatabase(ctx context.Context, id, name string) error {
	return c.Do(ctx, http.MethodDelete, c.hostingPath(id, "databases", name), nil, nil, nil)
}

// HostingCronJob is a cron job of the account.
type HostingCronJob struct {
	ID        string `json:"id"`
	Min       string `json:"min"`
	Hour      string `json:"hour"`
	Day       string `json:"day"`
	Month     string `json:"month"`
	Wday      string `json:"wday"`
	Command   string `json:"command"`
	Suspended bool   `json:"suspended"`
}

func (c *Client) ListHostingCronJobs(ctx context.Context, id string) ([]HostingCronJob, error) {
	var out []HostingCronJob
	return out, c.Do(ctx, http.MethodGet, c.hostingPath(id, "cron"), nil, nil, &out)
}

// AddHostingCronJob adds a job; the API answers with every job.
func (c *Client) AddHostingCronJob(ctx context.Context, id string, j HostingCronJob) ([]HostingCronJob, error) {
	var out []HostingCronJob
	body := map[string]any{"min": j.Min, "hour": j.Hour, "day": j.Day, "month": j.Month, "wday": j.Wday, "command": j.Command}
	return out, c.Do(ctx, http.MethodPost, c.hostingPath(id, "cron"), nil, body, &out)
}

func (c *Client) PatchHostingCronJob(ctx context.Context, id, job string, patch map[string]any) error {
	return c.Do(ctx, http.MethodPatch, c.hostingPath(id, "cron", job), nil, patch, nil)
}

func (c *Client) DeleteHostingCronJob(ctx context.Context, id, job string) error {
	return c.Do(ctx, http.MethodDelete, c.hostingPath(id, "cron", job), nil, nil, nil)
}
