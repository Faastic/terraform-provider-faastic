// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"context"
	"net/http"
	"strings"
)

// LBHealthCheck is a listener's health check. Path and ExpectStatus are
// set for HTTP checks only.
type LBHealthCheck struct {
	Protocol     string `json:"protocol,omitempty"`
	Path         string `json:"path,omitempty"`
	IntervalS    int64  `json:"intervalS,omitempty"`
	TimeoutS     int64  `json:"timeoutS,omitempty"`
	Retries      int64  `json:"retries,omitempty"`
	ExpectStatus string `json:"expectStatus,omitempty"`
}

// LBService is a listener of a load balancer ("service" in the API).
type LBService struct {
	ID              string        `json:"id"`
	Protocol        string        `json:"protocol"`
	ListenPort      int64         `json:"listenPort"`
	DestinationPort int64         `json:"destinationPort"`
	HTTPRedirect    bool          `json:"httpRedirect"`
	StickySessions  bool          `json:"stickySessions"`
	ProxyProtocol   bool          `json:"proxyProtocol"`
	HealthCheck     LBHealthCheck `json:"healthCheck"`
	CertificateIDs  []string      `json:"certificateIds"`
	// ManagedBy is set when Kubernetes owns the listener (platform PR #110):
	// "k8s:<namespace>/<service>/<port>". Absent on platforms without it.
	ManagedBy string `json:"managedBy"`
}

// LBTarget is where a load balancer sends traffic.
type LBTarget struct {
	ID              string `json:"id"`
	Kind            string `json:"kind"` // server | ip
	TargetServiceID string `json:"targetServiceId"`
	Address         string `json:"address"`
	Weight          int64  `json:"weight"`
	Enabled         bool   `json:"enabled"`
	Label           string `json:"label"`
	ResolvedAddress string `json:"resolvedAddress"`
	Health          string `json:"health"`
}

// LBLimits are the plan's limits.
type LBLimits struct {
	MaxServices     int64 `json:"maxServices"`
	MaxTargets      int64 `json:"maxTargets"`
	MaxCertificates int64 `json:"maxCertificates"`
	MaxConnections  int64 `json:"maxConnections"`
}

// LoadBalancer is GET /services/{id}/lb.
type LoadBalancer struct {
	ServiceID  string      `json:"serviceId"`
	Algorithm  string      `json:"algorithm"`
	IPv4       string      `json:"ipv4"`
	InSync     bool        `json:"inSync"`
	ApplyError string      `json:"applyError"`
	AppliedAt  string      `json:"appliedAt"`
	Services   []LBService `json:"services"`
	Targets    []LBTarget  `json:"targets"`
	Limits     LBLimits    `json:"limits"`
	// PrivateNetwork is the network it was ordered on (platform PR #136).
	PrivateNetwork *LBPrivateNetwork `json:"privateNetwork"`
}

// LBPrivateNetwork is a load balancer's private network and its address there.
type LBPrivateNetwork struct {
	ID      string `json:"id"`
	Address string `json:"address"`
}

// LoadBalancerSummary is one entry of GET /load-balancers.
type LoadBalancerSummary struct {
	ServiceID  string `json:"serviceId"`
	Status     string `json:"status"`
	Product    string `json:"product"`
	Label      string `json:"label"`
	IPv4       string `json:"ipv4"`
	InSync     bool   `json:"inSync"`
	ApplyError string `json:"applyError"`
}

// LBServiceInput is the body of POST and PATCH …/lb/services. Pointers
// leave a field out of a PATCH.
type LBServiceInput struct {
	Protocol        string         `json:"protocol,omitempty"`
	ListenPort      int64          `json:"listenPort,omitempty"`
	DestinationPort int64          `json:"destinationPort,omitempty"`
	HTTPRedirect    *bool          `json:"httpRedirect,omitempty"`
	StickySessions  *bool          `json:"stickySessions,omitempty"`
	ProxyProtocol   *bool          `json:"proxyProtocol,omitempty"`
	HealthCheck     *LBHealthCheck `json:"healthCheck,omitempty"`
	CertificateIDs  []string       `json:"certificateIds"`
}

// LBTargetInput is the body of POST and PATCH …/lb/targets.
type LBTargetInput struct {
	Kind      string `json:"kind,omitempty"`
	ServiceID string `json:"serviceId,omitempty"`
	Address   string `json:"address,omitempty"`
	Weight    int64  `json:"weight,omitempty"`
	Enabled   *bool  `json:"enabled,omitempty"`
}

// LBCertificate is an organization's load balancer certificate.
type LBCertificate struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Type        string   `json:"type"` // managed | uploaded
	Domains     []string `json:"domains"`
	CertPEM     string   `json:"certPem"`
	Fingerprint string   `json:"fingerprint"`
	NotBefore   string   `json:"notBefore"`
	NotAfter    string   `json:"notAfter"`
	Status      string   `json:"status"` // pending | issued | failed
	LastError   string   `json:"lastError"`
	HasKey      bool     `json:"hasKey"`
	InUse       int64    `json:"inUse"`
}

// LBCertificateInput is the body of POST /lb-certificates.
type LBCertificateInput struct {
	Type        string   `json:"type"`
	Name        string   `json:"name"`
	Domains     []string `json:"domains,omitempty"`
	Certificate string   `json:"certificate,omitempty"`
	PrivateKey  string   `json:"privateKey,omitempty"`
}

func (c *Client) lbPath(serviceID string, rest ...string) string {
	return c.orgPath(append([]string{"services", serviceID, "lb"}, rest...)...)
}

// ListLoadBalancers is GET /load-balancers.
func (c *Client) ListLoadBalancers(ctx context.Context) ([]LoadBalancerSummary, error) {
	var out []LoadBalancerSummary
	return out, c.Do(ctx, http.MethodGet, c.orgPath("load-balancers"), nil, nil, &out)
}

// GetLoadBalancer is GET /services/{id}/lb.
func (c *Client) GetLoadBalancer(ctx context.Context, serviceID string) (*LoadBalancer, error) {
	var out LoadBalancer
	if err := c.Do(ctx, http.MethodGet, c.lbPath(serviceID), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// AddLBService adds a listener. The API answers with the whole load
// balancer; the new listener is the one on in.ListenPort (unique per load
// balancer).
func (c *Client) AddLBService(ctx context.Context, serviceID string, in LBServiceInput) (*LoadBalancer, error) {
	var out LoadBalancer
	if err := c.Do(ctx, http.MethodPost, c.lbPath(serviceID, "services"), nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateLBService changes a listener.
func (c *Client) UpdateLBService(ctx context.Context, serviceID, listenerID string, in LBServiceInput) (*LoadBalancer, error) {
	var out LoadBalancer
	if err := c.Do(ctx, http.MethodPatch, c.lbPath(serviceID, "services", listenerID), nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteLBService removes a listener.
func (c *Client) DeleteLBService(ctx context.Context, serviceID, listenerID string) error {
	return c.Do(ctx, http.MethodDelete, c.lbPath(serviceID, "services", listenerID), nil, nil, nil)
}

// AddLBTarget adds a target; the API answers with the whole load balancer.
func (c *Client) AddLBTarget(ctx context.Context, serviceID string, in LBTargetInput) (*LoadBalancer, error) {
	var out LoadBalancer
	if err := c.Do(ctx, http.MethodPost, c.lbPath(serviceID, "targets"), nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateLBTarget changes a target's weight or switches it on or off.
func (c *Client) UpdateLBTarget(ctx context.Context, serviceID, targetID string, in LBTargetInput) (*LoadBalancer, error) {
	var out LoadBalancer
	if err := c.Do(ctx, http.MethodPatch, c.lbPath(serviceID, "targets", targetID), nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SetLBAlgorithm is PATCH /services/{id}/lb.
func (c *Client) SetLBAlgorithm(ctx context.Context, serviceID, algorithm string) (*LoadBalancer, error) {
	var out LoadBalancer
	if err := c.Do(ctx, http.MethodPatch, c.lbPath(serviceID), nil, map[string]string{"algorithm": algorithm}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteLBTarget removes a target.
func (c *Client) DeleteLBTarget(ctx context.Context, serviceID, targetID string) error {
	return c.Do(ctx, http.MethodDelete, c.lbPath(serviceID, "targets", targetID), nil, nil, nil)
}

// ListLBCertificates is GET /lb-certificates.
func (c *Client) ListLBCertificates(ctx context.Context) ([]LBCertificate, error) {
	var out []LBCertificate
	return out, c.Do(ctx, http.MethodGet, c.orgPath("lb-certificates"), nil, nil, &out)
}

// CreateLBCertificate uploads a certificate or requests a managed one.
func (c *Client) CreateLBCertificate(ctx context.Context, in LBCertificateInput) (*LBCertificate, error) {
	var out LBCertificate
	if err := c.Do(ctx, http.MethodPost, c.orgPath("lb-certificates"), nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RenameLBCertificate is PATCH /lb-certificates/{id}.
func (c *Client) RenameLBCertificate(ctx context.Context, id, name string) (*LBCertificate, error) {
	var out LBCertificate
	if err := c.Do(ctx, http.MethodPatch, c.orgPath("lb-certificates", id), nil, map[string]string{"name": name}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteLBCertificate is DELETE /lb-certificates/{id}; refused while a
// listener uses it.
func (c *Client) DeleteLBCertificate(ctx context.Context, id string) error {
	return c.Do(ctx, http.MethodDelete, c.orgPath("lb-certificates", id), nil, nil, nil)
}

// GetLBCertificate finds one certificate in the list (the API has no GET by
// id); a NotFound error when it is gone.
func (c *Client) GetLBCertificate(ctx context.Context, id string) (*LBCertificate, error) {
	certs, err := c.ListLBCertificates(ctx)
	if err != nil {
		return nil, err
	}
	for i := range certs {
		if strings.EqualFold(certs[i].ID, id) {
			return &certs[i], nil
		}
	}
	return nil, notFound(http.MethodGet, c.orgPath("lb-certificates", id), c.endpoint, "Certificate not found")
}
