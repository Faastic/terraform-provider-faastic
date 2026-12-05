// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"context"
	"net/http"
	"strings"
)

// Ordering and the lifecycle of billable services: POST /orders and
// /domains/order (payWith, Idempotency-Key: platform PR #128), GET
// /services/{id}/status, GET /subscriptions and DELETE /services/{id}
// (platform PLAN P4).

// OrderInput is the body of POST /orders.
type OrderInput struct {
	AcceptTerms bool   `json:"acceptTerms"`
	PayWith     string `json:"payWith"` // credit | postpaid
	ProjectID   string `json:"projectId"`
	// Exactly one of ProductID and ProductSlug (platform PR #131).
	ProductID    string `json:"productId,omitempty"`
	ProductSlug  string `json:"productSlug,omitempty"`
	Period       string `json:"period"`
	OSTemplateID string `json:"osTemplateId,omitempty"`
	ZoneID       string `json:"zoneId,omitempty"`
	Label        string `json:"label,omitempty"`
	SSHKey       string `json:"sshKey,omitempty"`
	// Managed databases and S3.
	Version             string `json:"version,omitempty"`
	Mode                string `json:"mode,omitempty"`
	NetworkID           string `json:"networkId,omitempty"`
	RestoreFromBackupID string `json:"restoreFromBackupId,omitempty"`
}

// DomainOrderInput is the body of POST /domains/order.
type DomainOrderInput struct {
	AcceptTerms bool   `json:"acceptTerms"`
	PayWith     string `json:"payWith"`
	Domain      string `json:"domain"`
	Action      string `json:"action"` // register | transfer
	Years       int64  `json:"years,omitempty"`
	AuthCode    string `json:"authCode,omitempty"`
	ProjectID   string `json:"projectId,omitempty"`
	ContactID   string `json:"contactId,omitempty"`
}

// OrderedService is the service of an order answer.
type OrderedService struct {
	ID     string `json:"id"`
	Type   string `json:"type"`
	Status string `json:"status"`
}

// OrderResult is the answer of an ordering route.
type OrderResult struct {
	Service OrderedService `json:"service"`
	Credit  *struct {
		ChargedMicros int64 `json:"chargedMicros"`
		BalanceMicros int64 `json:"balanceMicros"`
	} `json:"credit"`
}

// Order places an order with the caller's Idempotency-Key: a retry of the
// same key and body returns the same order, never a second one.
func (c *Client) Order(ctx context.Context, key string, in OrderInput) (*OrderResult, error) {
	var out OrderResult
	if err := c.do(ctx, http.MethodPost, c.orgPath("orders"), nil, in, &out, requestOpts{idemKey: key}); err != nil {
		return nil, err
	}
	return &out, nil
}

// OrderDomain registers or transfers a domain, like Order.
func (c *Client) OrderDomain(ctx context.Context, key string, in DomainOrderInput) (*OrderResult, error) {
	var out OrderResult
	if err := c.do(ctx, http.MethodPost, c.orgPath("domains", "order"), nil, in, &out, requestOpts{idemKey: key}); err != nil {
		return nil, err
	}
	return &out, nil
}

// ServiceStatus is GET /services/{id}/status.
type ServiceStatus struct {
	Service struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	} `json:"service"`
	Provisioning string `json:"provisioning"` // none | in_progress | failed | done
}

// GetServiceStatus reads the order and provisioning state of a service.
func (c *Client) GetServiceStatus(ctx context.Context, id string) (*ServiceStatus, error) {
	var out ServiceStatus
	if err := c.Do(ctx, http.MethodGet, c.orgPath("services", id, "status"), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Subscription is one entry of GET /subscriptions.
type Subscription struct {
	ID                string `json:"id"`
	ServiceID         string `json:"serviceId"`
	Period            string `json:"period"`
	Status            string `json:"status"`
	CancelAtPeriodEnd bool   `json:"cancelAtPeriodEnd"`
	// BillingMode: manual | auto (invoices), credit (PR #128), postpaid
	// (credit design step 9).
	BillingMode      string `json:"billingMode"`
	CurrentPeriodEnd string `json:"currentPeriodEnd"`
	PaidThrough      string `json:"paidThrough"`
}

// ListSubscriptions is GET /subscriptions.
func (c *Client) ListSubscriptions(ctx context.Context) ([]Subscription, error) {
	var out []Subscription
	return out, c.Do(ctx, http.MethodGet, c.orgPath("subscriptions"), nil, nil, &out)
}

// SubscriptionOf returns the subscription of a service, nil when it has none.
func (c *Client) SubscriptionOf(ctx context.Context, serviceID string) (*Subscription, error) {
	subs, err := c.ListSubscriptions(ctx)
	if err != nil {
		return nil, err
	}
	var best *Subscription
	for i := range subs {
		s := &subs[i]
		if !eqFold(s.ServiceID, serviceID) {
			continue
		}
		// Prefer the live one over an ended one.
		if best == nil || (best.Status != "active" && s.Status == "active") {
			best = s
		}
	}
	return best, nil
}

// Termination is the answer of DELETE /services/{id}.
type Termination struct {
	ID     string `json:"id"`
	Status string `json:"status"` // terminating | terminated
}

// TerminateService ends a service paid from credit or post-pay at once
// (DELETE /services/{id}, platform PR #131). It answers 202 "terminating"
// (repeated calls too) and 200 "terminated" once done; a 409 carries the
// reason subscription_service, delete_protected or domain_not_deletable.
func (c *Client) TerminateService(ctx context.Context, id string) (*Termination, error) {
	var out Termination
	if err := c.Do(ctx, http.MethodDelete, c.orgPath("services", id), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SetProtection is PATCH /services/{id}/protection.
func (c *Client) SetProtection(ctx context.Context, id string, p ServiceProtection) (*ServiceProtection, error) {
	var out ServiceProtection
	if err := c.Do(ctx, http.MethodPatch, c.orgPath("services", id, "protection"), nil, p, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SetLabels is PUT /services/{id}/labels (replaces every label).
func (c *Client) SetLabels(ctx context.Context, id string, labels map[string]string) error {
	if labels == nil {
		labels = map[string]string{}
	}
	return c.Do(ctx, http.MethodPut, c.orgPath("services", id, "labels"), nil, map[string]any{"labels": labels}, nil)
}

func eqFold(a, b string) bool { return strings.EqualFold(a, b) }
