// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package client

// Typed calls of the routes the provider uses. Field names are the API's
// (platform: api/apps/api/src/routes). Unknown response fields are ignored.

import (
	"context"
	"net/http"
)

// ---------------------------------------------------------------------------
// Token: GET /v1/api-token

// TokenInfo is the answer of GET /v1/api-token: the organization the token
// is bound to and its narrowing (null = unrestricted).
type TokenInfo struct {
	OrganizationID   string   `json:"organizationId"`
	OrganizationName string   `json:"organizationName"`
	Name             string   `json:"name"`
	Scope            string   `json:"scope"` // read | read_write
	ExpiresAt        string   `json:"expiresAt"`
	Areas            []string `json:"areas"`
	ProjectIDs       []string `json:"projectIds"`
	ServiceIDs       []string `json:"serviceIds"`
}

// WhoAmI identifies the token.
func (c *Client) WhoAmI(ctx context.Context) (*TokenInfo, error) {
	var out TokenInfo
	if err := c.Do(ctx, http.MethodGet, "/v1/api-token", nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ---------------------------------------------------------------------------
// Projects: /orgs/{org}/projects

// Project is a project of the organization.
type Project struct {
	ID        string `json:"id"`
	Slug      string `json:"slug"`
	Name      string `json:"name"`
	IsDefault bool   `json:"isDefault"`
}

func (c *Client) ListProjects(ctx context.Context) ([]Project, error) {
	var out []Project
	return out, c.Do(ctx, http.MethodGet, c.orgPath("projects"), nil, nil, &out)
}

func (c *Client) GetProject(ctx context.Context, id string) (*Project, error) {
	var out Project
	if err := c.Do(ctx, http.MethodGet, c.orgPath("projects", id), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) CreateProject(ctx context.Context, name string) (*Project, error) {
	var out Project
	if err := c.Do(ctx, http.MethodPost, c.orgPath("projects"), nil, map[string]string{"name": name}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) RenameProject(ctx context.Context, id, name string) (*Project, error) {
	var out Project
	if err := c.Do(ctx, http.MethodPatch, c.orgPath("projects", id), nil, map[string]string{"name": name}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DeleteProject(ctx context.Context, id string) error {
	return c.Do(ctx, http.MethodDelete, c.orgPath("projects", id), nil, nil, nil)
}

// ---------------------------------------------------------------------------
// Services: /orgs/{org}/services (read-only in Phase 1)

// ServiceProject is the project a service belongs to.
type ServiceProject struct {
	ID   string `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
}

// ServiceProtection is a service's delete and rebuild protection.
type ServiceProtection struct {
	Delete  bool `json:"delete"`
	Rebuild bool `json:"rebuild"`
}

// Service is a service as GET /services returns it.
type Service struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	Status      string `json:"status"`
	ProductID   string `json:"productId"`
	ProductSlug string `json:"productSlug"` // platform PR #131
	// BillingMode: credit | postpaid | manual | auto (invoices); "" on an
	// API before platform PR #131.
	BillingMode string `json:"billingMode"`
	// Label is "Plan · name" for display; Name is the service's own name
	// (platform PR #136), "" on an older API.
	Label       string            `json:"label"`
	Name        string            `json:"name"`
	ProductName string            `json:"productName"`
	EndingAt    string            `json:"endingAt"`
	Project     ServiceProject    `json:"project"`
	NextDueDate string            `json:"nextDueDate"`
	PaidThrough string            `json:"paidThrough"`
	Protection  ServiceProtection `json:"protection"`
	Labels      map[string]string `json:"labels"`
	CreatedAt   string            `json:"createdAt"`
}

func (c *Client) ListServices(ctx context.Context) ([]Service, error) {
	var out []Service
	return out, c.Do(ctx, http.MethodGet, c.orgPath("services"), nil, nil, &out)
}

// RenameService sets a service's display name (platform PR #136). Domains
// and hosting are named by their domain: 409 name_is_domain.
func (c *Client) RenameService(ctx context.Context, id, name string) error {
	return c.Do(ctx, http.MethodPut, c.orgPath("services", id, "name"), nil, map[string]string{"name": name}, nil)
}

// PlanChange is the answer of POST /subscriptions/{id}/change-plan.
type PlanChange struct {
	Kind         string `json:"kind"`
	EffectiveAt  string `json:"effectiveAt"`
	MonthlyCents int64  `json:"monthlyCents"`
	CheckoutURL  string `json:"checkoutUrl"`
}

// ChangePlan moves a subscription to another plan. On credit or post-pay
// (platform PR #136) it applies at once, without an invoice; an upgrade
// needs 24 hours of the new rate (402 insufficient_credit / limit_reached).
func (c *Client) ChangePlan(ctx context.Context, subscriptionID, productID, productSlug string) (*PlanChange, error) {
	body := map[string]string{}
	if productSlug != "" {
		body["productSlug"] = productSlug
	} else {
		body["productId"] = productID
	}
	var out PlanChange
	if err := c.Do(ctx, http.MethodPost, c.orgPath("subscriptions", subscriptionID, "change-plan"), nil, body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) GetService(ctx context.Context, id string) (*Service, error) {
	var out Service
	if err := c.Do(ctx, http.MethodGet, c.orgPath("services", id), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ---------------------------------------------------------------------------
// Catalog: GET /v1/catalog (public, brand resolved from the API host)

// Price is one billing period of a product.
type Price struct {
	Period        string `json:"period"`
	AmountCents   int64  `json:"amountCents"`
	SetupFeeCents int64  `json:"setupFeeCents"`
	Currency      string `json:"currency"`
}

// Availability is a product's stock.
type Availability struct {
	Available bool `json:"available"`
	Unlimited bool `json:"unlimited"`
}

// Product is a product for sale.
type Product struct {
	ID string `json:"id"`
	// Slug is stable across renames (platform PLAN P6); "" until the
	// platform sends it.
	Slug         string       `json:"slug"`
	Type         string       `json:"type"`
	Name         string       `json:"name"`
	Description  string       `json:"description"`
	Availability Availability `json:"availability"`
	// Spec is the product's technical description; managed databases carry
	// their engine in spec.engine.
	Spec   map[string]any `json:"spec"`
	Prices []Price        `json:"prices"`
}

// OSTemplate is an OS image orderable for servers.
type OSTemplate struct {
	ID        string   `json:"id"`
	Slug      string   `json:"slug"`
	OSFamily  string   `json:"osFamily"`
	OSName    string   `json:"osName"`
	OSVersion string   `json:"osVersion"`
	Label     string   `json:"label"`
	IsDefault bool     `json:"isDefault"`
	ZoneIDs   []string `json:"zoneIds"`
}

// Zone is a location services can be ordered in.
type Zone struct {
	ID          string `json:"id"`
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	CountryCode string `json:"countryCode"`
	City        string `json:"city"`
	Description string `json:"description"`
}

// Catalog is GET /v1/catalog.
type Catalog struct {
	Products    []Product    `json:"products"`
	OSTemplates []OSTemplate `json:"osTemplates"`
	Zones       []Zone       `json:"zones"`
}

// GetCatalog reads the public catalog (no token is sent: it is a public lookup).
func (c *Client) GetCatalog(ctx context.Context) (*Catalog, error) {
	var out Catalog
	if err := c.do(ctx, http.MethodGet, "/v1/catalog", nil, nil, &out, requestOpts{noAuth: true}); err != nil {
		return nil, err
	}
	return &out, nil
}

// ---------------------------------------------------------------------------
// DNS: /orgs/{org}/dns/zones

// DNSZone is a hosted zone.
type DNSZone struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	ProjectID string `json:"projectId"`
	ServiceID string `json:"serviceId"`
	DNSSEC    bool   `json:"dnssec"`
	Serial    int64  `json:"serial"`
}

// DNSRecord is one record value. Name is the full name without a trailing dot.
type DNSRecord struct {
	ID       string `json:"id"`
	ZoneID   string `json:"zoneId"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	Content  string `json:"content"`
	TTL      int64  `json:"ttl"`
	Priority *int64 `json:"priority"`
	Disabled bool   `json:"disabled"`
}

// DNSZoneDetail is GET /dns/zones/{id}.
type DNSZoneDetail struct {
	Zone            DNSZone     `json:"zone"`
	Records         []DNSRecord `json:"records"`
	DelegatedToUs   bool        `json:"delegatedToUs"`
	DomainServiceID string      `json:"domainServiceId"`
}

// DNSZoneCreate is the body of POST /dns/zones.
type DNSZoneCreate struct {
	Name             string `json:"name"`
	ProjectID        string `json:"projectId,omitempty"`
	DNSSEC           bool   `json:"dnssec,omitempty"`
	PointNameservers bool   `json:"pointNameservers,omitempty"`
}

// DNSZoneCreated is the answer of POST /dns/zones.
type DNSZoneCreated struct {
	DNSZone
	NameserversPointed bool   `json:"nameserversPointed"`
	NameserverError    string `json:"nameserverError"`
}

func (c *Client) ListDNSZones(ctx context.Context) ([]DNSZone, error) {
	var out struct {
		Zones []DNSZone `json:"zones"`
	}
	return out.Zones, c.Do(ctx, http.MethodGet, c.orgPath("dns", "zones"), nil, nil, &out)
}

func (c *Client) GetDNSZone(ctx context.Context, id string) (*DNSZoneDetail, error) {
	var out DNSZoneDetail
	if err := c.Do(ctx, http.MethodGet, c.orgPath("dns", "zones", id), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) CreateDNSZone(ctx context.Context, in DNSZoneCreate) (*DNSZoneCreated, error) {
	var out DNSZoneCreated
	if err := c.Do(ctx, http.MethodPost, c.orgPath("dns", "zones"), nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DeleteDNSZone(ctx context.Context, id string) error {
	return c.Do(ctx, http.MethodDelete, c.orgPath("dns", "zones", id), nil, nil, nil)
}

// SetDNSSEC switches signing on or off (off withdraws the DS first, unsigning later).
func (c *Client) SetDNSSEC(ctx context.Context, zoneID string, enabled bool) error {
	return c.Do(ctx, http.MethodPost, c.orgPath("dns", "zones", zoneID, "dnssec"), nil, map[string]bool{"enabled": enabled}, nil)
}

// DNSRecordInput is the body of a record create (all fields) or update
// (content, ttl, priority only; name and type cannot change).
type DNSRecordInput struct {
	Name     string `json:"name,omitempty"`
	Type     string `json:"type,omitempty"`
	Content  string `json:"content,omitempty"`
	TTL      int64  `json:"ttl,omitempty"`
	Priority *int64 `json:"priority,omitempty"`
}

func (c *Client) CreateDNSRecord(ctx context.Context, zoneID string, in DNSRecordInput) (*DNSRecord, error) {
	var out DNSRecord
	if err := c.Do(ctx, http.MethodPost, c.orgPath("dns", "zones", zoneID, "records"), nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) UpdateDNSRecord(ctx context.Context, zoneID, recordID string, in DNSRecordInput) (*DNSRecord, error) {
	in.Name, in.Type = "", ""
	var out DNSRecord
	if err := c.Do(ctx, http.MethodPatch, c.orgPath("dns", "zones", zoneID, "records", recordID), nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DeleteDNSRecord(ctx context.Context, zoneID, recordID string) error {
	return c.Do(ctx, http.MethodDelete, c.orgPath("dns", "zones", zoneID, "records", recordID), nil, nil, nil)
}

// GetDNSRecord finds one record in its zone (the API has no single-record
// read). A missing zone or record is a not-found APIError.
func (c *Client) GetDNSRecord(ctx context.Context, zoneID, recordID string) (*DNSRecord, error) {
	z, err := c.GetDNSZone(ctx, zoneID)
	if err != nil {
		return nil, err
	}
	for i := range z.Records {
		if z.Records[i].ID == recordID {
			return &z.Records[i], nil
		}
	}
	return nil, notFound(http.MethodGet, c.orgPath("dns", "zones", zoneID, "records", recordID), c.endpoint, "Record not found")
}

// ---------------------------------------------------------------------------
// Private networks: /orgs/{org}/networks

// NetworkMember is a service attached to a private network.
type NetworkMember struct {
	ServiceID string `json:"serviceId"`
	NIC       string `json:"nic"`
	Address   string `json:"address"`
}

// PrivateNetwork is a private network and its members.
type PrivateNetwork struct {
	ID      string          `json:"id"`
	Name    string          `json:"name"`
	CIDR    string          `json:"cidr"`
	VLANTag int64           `json:"vlanTag"`
	Members []NetworkMember `json:"members"`
}

func (c *Client) ListNetworks(ctx context.Context) ([]PrivateNetwork, error) {
	var out []PrivateNetwork
	return out, c.Do(ctx, http.MethodGet, c.orgPath("networks"), nil, nil, &out)
}

// GetNetwork is GET /networks/{id} (platform PR #131).
func (c *Client) GetNetwork(ctx context.Context, id string) (*PrivateNetwork, error) {
	var out PrivateNetwork
	if err := c.Do(ctx, http.MethodGet, c.orgPath("networks", id), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RenameNetwork is PATCH /networks/{id}: only the name changes.
func (c *Client) RenameNetwork(ctx context.Context, id, name string) (*PrivateNetwork, error) {
	var out PrivateNetwork
	if err := c.Do(ctx, http.MethodPatch, c.orgPath("networks", id), nil, map[string]string{"name": name}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) CreateNetwork(ctx context.Context, name, cidr string) (*PrivateNetwork, error) {
	var out PrivateNetwork
	if err := c.Do(ctx, http.MethodPost, c.orgPath("networks"), nil, map[string]string{"name": name, "cidr": cidr}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DeleteNetwork(ctx context.Context, id string) error {
	return c.Do(ctx, http.MethodDelete, c.orgPath("networks", id), nil, nil, nil)
}

func (c *Client) AttachToNetwork(ctx context.Context, networkID, serviceID string) (*NetworkMember, error) {
	var out NetworkMember
	if err := c.Do(ctx, http.MethodPost, c.orgPath("networks", networkID, "attach"), nil, map[string]string{"serviceId": serviceID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DetachFromNetwork(ctx context.Context, networkID, serviceID string) error {
	return c.Do(ctx, http.MethodPost, c.orgPath("networks", networkID, "detach"), nil, map[string]string{"serviceId": serviceID}, nil)
}

// ---------------------------------------------------------------------------
// Firewall templates: /orgs/{org}/firewalls

// FirewallRule is one inbound rule. Action is ACCEPT, DROP or REJECT; the
// others are optional (proto tcp|udp|icmp).
type FirewallRule struct {
	Action  string `json:"action"`
	Proto   string `json:"proto,omitempty"`
	DPort   string `json:"dport,omitempty"`
	Source  string `json:"source,omitempty"`
	Comment string `json:"comment,omitempty"`
}

// FirewallServer is a server a template is applied to.
type FirewallServer struct {
	ServiceID    string `json:"serviceId"`
	LastSyncedAt string `json:"lastSyncedAt"`
	LastError    string `json:"lastError"`
}

// Firewall is a firewall template.
type Firewall struct {
	ID      string           `json:"id"`
	Name    string           `json:"name"`
	Rules   []FirewallRule   `json:"rules"`
	Servers []FirewallServer `json:"servers"`
}

type firewallInput struct {
	Name  string         `json:"name"`
	Rules []FirewallRule `json:"rules"`
}

func (c *Client) ListFirewalls(ctx context.Context) ([]Firewall, error) {
	var out []Firewall
	return out, c.Do(ctx, http.MethodGet, c.orgPath("firewalls"), nil, nil, &out)
}

// GetFirewall is GET /firewalls/{id} (platform PR #131).
func (c *Client) GetFirewall(ctx context.Context, id string) (*Firewall, error) {
	var out Firewall
	if err := c.Do(ctx, http.MethodGet, c.orgPath("firewalls", id), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) CreateFirewall(ctx context.Context, name string, rules []FirewallRule) (*Firewall, error) {
	if rules == nil {
		rules = []FirewallRule{}
	}
	var out Firewall
	if err := c.Do(ctx, http.MethodPost, c.orgPath("firewalls"), nil, firewallInput{Name: name, Rules: rules}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateFirewall replaces name and rules; a rule change reaches every server the template is on.
func (c *Client) UpdateFirewall(ctx context.Context, id, name string, rules []FirewallRule) (*Firewall, error) {
	if rules == nil {
		rules = []FirewallRule{}
	}
	var out Firewall
	if err := c.Do(ctx, http.MethodPut, c.orgPath("firewalls", id), nil, firewallInput{Name: name, Rules: rules}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DeleteFirewall(ctx context.Context, id string) error {
	return c.Do(ctx, http.MethodDelete, c.orgPath("firewalls", id), nil, nil, nil)
}

func (c *Client) ApplyFirewall(ctx context.Context, id string, serviceIDs ...string) (*Firewall, error) {
	var out Firewall
	if err := c.Do(ctx, http.MethodPost, c.orgPath("firewalls", id, "apply"), nil, map[string][]string{"serviceIds": serviceIDs}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) RemoveFirewall(ctx context.Context, id string, serviceIDs ...string) (*Firewall, error) {
	var out Firewall
	if err := c.Do(ctx, http.MethodPost, c.orgPath("firewalls", id, "remove"), nil, map[string][]string{"serviceIds": serviceIDs}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ---------------------------------------------------------------------------
// Domain contacts: /orgs/{org}/domain-contacts

// DomainContact is a saved registry contact.
type DomainContact struct {
	ID          string `json:"id,omitempty"`
	Label       string `json:"label,omitempty"`
	FirstName   string `json:"firstName"`
	LastName    string `json:"lastName"`
	Email       string `json:"email"`
	Phone       string `json:"phone"`
	CompanyName string `json:"companyName,omitempty"`
	Street      string `json:"street"`
	Number      string `json:"number,omitempty"`
	Zipcode     string `json:"zipcode"`
	City        string `json:"city"`
	Country     string `json:"country"`
}

func (c *Client) ListDomainContacts(ctx context.Context) ([]DomainContact, error) {
	var out []DomainContact
	return out, c.Do(ctx, http.MethodGet, c.orgPath("domain-contacts"), nil, nil, &out)
}

// GetDomainContact is GET /domain-contacts/{id} (platform PR #131).
func (c *Client) GetDomainContact(ctx context.Context, id string) (*DomainContact, error) {
	var out DomainContact
	if err := c.Do(ctx, http.MethodGet, c.orgPath("domain-contacts", id), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) CreateDomainContact(ctx context.Context, in DomainContact) (*DomainContact, error) {
	in.ID = ""
	var out DomainContact
	if err := c.Do(ctx, http.MethodPost, c.orgPath("domain-contacts"), nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DeleteDomainContact(ctx context.Context, id string) error {
	return c.Do(ctx, http.MethodDelete, c.orgPath("domain-contacts", id), nil, nil, nil)
}

// notFound is the APIError of a lookup the client does itself in a list.
func notFound(method, path, endpoint, msg string) *APIError {
	return &APIError{Method: method, Path: path, Endpoint: endpoint, Status: http.StatusNotFound, Code: CodeNotFound, Message: msg}
}
