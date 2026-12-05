// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"context"
	"encoding/base64"
	"net/http"
	"strings"
)

// Managed Kubernetes (platform PR #110): /orgs/{org}/kubernetes and
// /orgs/{org}/services/{id}/kubernetes. A cluster is ordered through the
// cart (a service item with a `kubernetes` field).

// K8sPlan is a cluster plan of GET /kubernetes/options.
type K8sPlan struct {
	ID          string      `json:"id"`
	Name        string      `json:"name"`
	Description string      `json:"description"`
	Spec        K8sPlanSpec `json:"spec"`
	Prices      []Price     `json:"prices"`
}

// K8sPlanSpec is what a cluster plan includes.
type K8sPlanSpec struct {
	NodeVCPU       int64 `json:"nodeVcpu"`
	NodeRAMMb      int64 `json:"nodeRamMb"`
	NodeDiskGb     int64 `json:"nodeDiskGb"`
	IncludedNodes  int64 `json:"includedNodes"`
	MaxNodes       int64 `json:"maxNodes"`
	RegistryGb     int64 `json:"registryGb"`
	ExtraNodeCents int64 `json:"extraNodeCents"`
}

// K8sVersion is an orderable Kubernetes version.
type K8sVersion struct {
	Version string `json:"version"`
	Minor   string `json:"minor"`
	State   string `json:"state"` // available | default
}

// K8sOptions is GET /kubernetes/options.
type K8sOptions struct {
	Plans    []K8sPlan    `json:"plans"`
	Versions []K8sVersion `json:"versions"`
	Zones    []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Slug string `json:"slug"`
	} `json:"zones"`
	Networks []struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		CIDR   string `json:"cidr"`
		ZoneID string `json:"zoneId"`
	} `json:"networks"`
	DNSZones []string `json:"dnsZones"`
}

func (c *Client) GetK8sOptions(ctx context.Context) (*K8sOptions, error) {
	var out K8sOptions
	if err := c.Do(ctx, http.MethodGet, c.orgPath("kubernetes", "options"), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// K8sNode is a VM of a cluster.
type K8sNode struct {
	Name    string `json:"name"`
	Role    string `json:"role"` // control_plane | node | registry | storage
	State   string `json:"state"`
	Address string `json:"address"`
	Version string `json:"version"`
	Ready   *bool  `json:"ready"`
}

// K8sTask is the task a cluster is running.
type K8sTask struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Summary string `json:"summary"`
	Status  string `json:"status"`
}

// K8sCluster is GET /services/{id}/kubernetes.
type K8sCluster struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	ServiceStatus     string   `json:"serviceStatus"`
	State             string   `json:"state"` // creating | running | updating | degraded | failed | suspended | deleting | deleted
	StateDetail       string   `json:"stateDetail"`
	Version           string   `json:"version"`
	TargetVersion     string   `json:"targetVersion"`
	UpgradesAvailable []string `json:"upgradesAvailable"`
	Hostname          string   `json:"hostname"`
	Endpoint          string   `json:"endpoint"`
	PublicIPv4        string   `json:"publicIpv4"`
	PublicIPv6        string   `json:"publicIpv6"`
	PrivateNetwork    *struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		CIDR string `json:"cidr"`
	} `json:"privateNetwork"`
	APIAccess string `json:"apiAccess"`
	NodeCount int64  `json:"nodeCount"`
	Plan      *struct {
		ProductID     string `json:"productId"`
		Name          string `json:"name"`
		IncludedNodes int64  `json:"includedNodes"`
		MaxNodes      int64  `json:"maxNodes"`
	} `json:"plan"`
	Nodes    []K8sNode `json:"nodes"`
	Registry struct {
		InternalName string `json:"internalName"`
		PublicName   string `json:"publicName"`
	} `json:"registry"`
	Addons struct {
		Ingress     bool `json:"ingress"`
		CertManager bool `json:"certManager"`
	} `json:"addons"`
	Maintenance struct {
		DayOfWeek int64 `json:"dayOfWeek"`
		Hour      int64 `json:"hour"`
	} `json:"maintenance"`
	AutoUpgrade bool `json:"autoUpgrade"`
	Caps        struct {
		MaxNodes           *int64 `json:"maxNodes"`
		MaxVolumeGb        *int64 `json:"maxVolumeGb"`
		ExtraLoadBalancers *int64 `json:"extraLoadBalancers"`
	} `json:"caps"`
	APICaPem string   `json:"apiCaPem"`
	Task     *K8sTask `json:"task"`
}

// Cluster states the provider waits for.
const (
	K8sStateRunning  = "running"
	K8sStateFailed   = "failed"
	K8sStateDegraded = "degraded"
)

func (c *Client) k8sPath(serviceID string, rest ...string) string {
	return c.orgPath(append([]string{"services", serviceID, "kubernetes"}, rest...)...)
}

// ListK8sClusters is GET /kubernetes.
func (c *Client) ListK8sClusters(ctx context.Context) ([]K8sCluster, error) {
	var out []K8sCluster
	return out, c.Do(ctx, http.MethodGet, c.orgPath("kubernetes"), nil, nil, &out)
}

func (c *Client) GetK8sCluster(ctx context.Context, serviceID string) (*K8sCluster, error) {
	var out K8sCluster
	if err := c.Do(ctx, http.MethodGet, c.k8sPath(serviceID), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// K8sSettings is the body of PATCH /services/{id}/kubernetes; nil fields
// are left out.
type K8sSettings struct {
	AutoUpgrade *bool `json:"autoUpgrade,omitempty"`
	Maintenance *struct {
		DayOfWeek int64 `json:"dayOfWeek"`
		Hour      int64 `json:"hour"`
	} `json:"maintenance,omitempty"`
	Addons *K8sAddons `json:"addons,omitempty"`
}

// K8sAddons switches the bundled add-ons.
type K8sAddons struct {
	Ingress     *bool `json:"ingress,omitempty"`
	CertManager *bool `json:"certManager,omitempty"`
}

func (c *Client) PatchK8sCluster(ctx context.Context, serviceID string, in K8sSettings) (*K8sCluster, error) {
	var out K8sCluster
	return &out, c.Do(ctx, http.MethodPatch, c.k8sPath(serviceID), nil, in, &out)
}

// SetK8sHostname sets the cluster's own hostname; "" removes it.
func (c *Client) SetK8sHostname(ctx context.Context, serviceID, hostname string) (*K8sCluster, error) {
	var h *string
	if hostname != "" {
		h = &hostname
	}
	var out K8sCluster
	return &out, c.Do(ctx, http.MethodPut, c.k8sPath(serviceID, "hostname"), nil, map[string]*string{"hostname": h}, &out)
}

func (c *Client) SetK8sNodeCount(ctx context.Context, serviceID string, count int64) (*K8sCluster, error) {
	var out K8sCluster
	return &out, c.Do(ctx, http.MethodPut, c.k8sPath(serviceID, "nodes"), nil, map[string]int64{"count": count}, &out)
}

func (c *Client) UpgradeK8s(ctx context.Context, serviceID, version string) (*K8sCluster, error) {
	var out K8sCluster
	return &out, c.Do(ctx, http.MethodPost, c.k8sPath(serviceID, "upgrade"), nil, map[string]string{"version": version}, &out)
}

// K8sAPIRule is one range allowed to reach the cluster's API.
type K8sAPIRule struct {
	CIDR  string  `json:"cidr"`
	Label *string `json:"label"`
}

// K8sAPIAccess is who may reach the cluster's API.
type K8sAPIAccess struct {
	Mode  string       `json:"mode"` // anywhere | list | private
	Rules []K8sAPIRule `json:"rules"`
}

func (c *Client) GetK8sAPIAccess(ctx context.Context, serviceID string) (*K8sAPIAccess, error) {
	var out K8sAPIAccess
	if err := c.Do(ctx, http.MethodGet, c.k8sPath(serviceID, "api-access"), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) SetK8sAPIAccess(ctx context.Context, serviceID string, in K8sAPIAccess) (*K8sAPIAccess, error) {
	if in.Rules == nil {
		in.Rules = []K8sAPIRule{}
	}
	var out K8sAPIAccess
	return &out, c.Do(ctx, http.MethodPut, c.k8sPath(serviceID, "api-access"), nil, in, &out)
}

func (c *Client) SetK8sVolumeLimit(ctx context.Context, serviceID string, gb int64) error {
	return c.Do(ctx, http.MethodPut, c.k8sPath(serviceID, "volume-limit"), nil, map[string]int64{"gb": gb}, nil)
}

func (c *Client) SetK8sLoadBalancerLimit(ctx context.Context, serviceID string, count int64) error {
	return c.Do(ctx, http.MethodPut, c.k8sPath(serviceID, "load-balancer-limit"), nil, map[string]int64{"count": count}, nil)
}

// K8sStorage is GET /services/{id}/kubernetes/volumes (the limit part).
type K8sStorage struct {
	MaxGb  int64 `json:"maxGb"`
	UsedGb int64 `json:"usedGb"`
}

func (c *Client) GetK8sStorage(ctx context.Context, serviceID string) (*K8sStorage, error) {
	var out K8sStorage
	if err := c.Do(ctx, http.MethodGet, c.k8sPath(serviceID, "volumes"), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// K8sAppBackupsS3 is where app backups go.
type K8sAppBackupsS3 struct {
	Endpoint        string `json:"endpoint"`
	Region          string `json:"region,omitempty"`
	Bucket          string `json:"bucket"`
	Prefix          string `json:"prefix,omitempty"`
	AccessKeyID     string `json:"accessKeyId"`
	SecretAccessKey string `json:"secretAccessKey,omitempty"`
}

// K8sAppBackupsSchedule is the daily backup.
type K8sAppBackupsSchedule struct {
	Hour     int64 `json:"hour"`
	KeepDays int64 `json:"keepDays"`
}

// K8sAppBackupsInput is the body of PUT …/backups/apps.
type K8sAppBackupsInput struct {
	Enabled  bool                   `json:"enabled"`
	S3       *K8sAppBackupsS3       `json:"s3,omitempty"`
	Schedule *K8sAppBackupsSchedule `json:"schedule,omitempty"`
	Volumes  *bool                  `json:"volumes,omitempty"`
}

// K8sAppBackups is the app backup part of GET …/backups.
type K8sAppBackups struct {
	Configured bool `json:"configured"`
	Enabled    bool `json:"enabled"`
	S3         *struct {
		Endpoint    string `json:"endpoint"`
		Region      string `json:"region"`
		Bucket      string `json:"bucket"`
		Prefix      string `json:"prefix"`
		AccessKeyID string `json:"accessKeyId"`
	} `json:"s3"`
	Schedule *K8sAppBackupsSchedule `json:"schedule"`
	Volumes  bool                   `json:"volumes"`
	Error    string                 `json:"error"`
}

func (c *Client) GetK8sAppBackups(ctx context.Context, serviceID string) (*K8sAppBackups, error) {
	var out struct {
		Apps K8sAppBackups `json:"apps"`
	}
	if err := c.Do(ctx, http.MethodGet, c.k8sPath(serviceID, "backups"), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out.Apps, nil
}

func (c *Client) SetK8sAppBackups(ctx context.Context, serviceID string, in K8sAppBackupsInput) error {
	return c.Do(ctx, http.MethodPut, c.k8sPath(serviceID, "backups", "apps"), nil, in, nil)
}

// K8sRegistryToken is a registry login (never with its password, except
// right after creation).
type K8sRegistryToken struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Username  string `json:"username"`
	Scope     string `json:"scope"`
	ExpiresAt string `json:"expiresAt"`
	Revoked   bool   `json:"revoked"`
	Password  string `json:"password"`
}

func (c *Client) ListK8sRegistryTokens(ctx context.Context, serviceID string) ([]K8sRegistryToken, error) {
	var out []K8sRegistryToken
	return out, c.Do(ctx, http.MethodGet, c.k8sPath(serviceID, "registry", "tokens"), nil, nil, &out)
}

// CreateK8sRegistryToken creates a token; days 0 = no expiry.
func (c *Client) CreateK8sRegistryToken(ctx context.Context, serviceID, name, scope string, days int64) (*K8sRegistryToken, error) {
	body := map[string]any{"name": name, "scope": scope}
	if days > 0 {
		body["days"] = days
	}
	var out K8sRegistryToken
	if err := c.Do(ctx, http.MethodPost, c.k8sPath(serviceID, "registry", "tokens"), nil, body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) RevokeK8sRegistryToken(ctx context.Context, serviceID, tokenID string) error {
	return c.Do(ctx, http.MethodDelete, c.k8sPath(serviceID, "registry", "tokens", tokenID), nil, nil, nil)
}

// K8sKubeconfig is a new kubeconfig (shown once).
type K8sKubeconfig struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Role       string `json:"role"`
	ExpiresAt  string `json:"expiresAt"`
	Kubeconfig string `json:"kubeconfig"`
}

// CreateK8sKubeconfig mints a kubeconfig valid for hours (≤ 24 through an
// API token).
func (c *Client) CreateK8sKubeconfig(ctx context.Context, serviceID, name, role string, hours int64) (*K8sKubeconfig, error) {
	var out K8sKubeconfig
	body := map[string]any{"name": name, "role": role, "hours": hours}
	if err := c.Do(ctx, http.MethodPost, c.k8sPath(serviceID, "kubeconfigs"), nil, body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) RevokeK8sKubeconfig(ctx context.Context, serviceID, id string) error {
	return c.Do(ctx, http.MethodDelete, c.k8sPath(serviceID, "kubeconfigs", id), nil, nil, nil)
}

// KubeconfigParts are the fields a kubernetes or helm provider block needs.
type KubeconfigParts struct {
	Server string
	CAPem  string
	Token  string
}

// ParseKubeconfig reads server, CA and token from the single-cluster,
// single-user kubeconfig the platform renders.
func ParseKubeconfig(kc string) KubeconfigParts {
	var p KubeconfigParts
	for _, line := range strings.Split(kc, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		switch k {
		case "server":
			p.Server = v
		case "certificate-authority-data":
			if b, err := base64.StdEncoding.DecodeString(v); err == nil {
				p.CAPem = string(b)
			}
		case "token":
			p.Token = v
		}
	}
	return p
}

// CartItem is one service item of POST /cart/checkout.
type CartItem struct {
	Kind        string         `json:"kind"` // service
	ProductID   string         `json:"productId,omitempty"`
	ProductSlug string         `json:"productSlug,omitempty"`
	Period      string         `json:"period"`
	Label       string         `json:"label,omitempty"`
	ZoneID      string         `json:"zoneId,omitempty"`
	Kubernetes  *K8sOrderInput `json:"kubernetes,omitempty"`
}

// K8sOrderInput is the `kubernetes` field of a cart item.
type K8sOrderInput struct {
	Name      string       `json:"name"`
	Hostname  string       `json:"hostname,omitempty"`
	Version   string       `json:"version,omitempty"`
	NodeCount int64        `json:"nodeCount,omitempty"`
	NetworkID string       `json:"networkId,omitempty"`
	APIAccess string       `json:"apiAccess,omitempty"`
	APIRules  []K8sAPIRule `json:"apiRules,omitempty"`
	Addons    *K8sAddons   `json:"addons,omitempty"`
}

// CartCheckoutInput is the body of POST /cart/checkout.
type CartCheckoutInput struct {
	AcceptTerms bool       `json:"acceptTerms"`
	PayWith     string     `json:"payWith"`
	ProjectID   string     `json:"projectId,omitempty"`
	Items       []CartItem `json:"items"`
}

// CartResult is the answer of a checkout on credit or post-pay.
type CartResult struct {
	Services []struct {
		ID     string `json:"id"`
		Type   string `json:"type"`
		Status string `json:"status"`
	} `json:"services"`
	Credit *struct {
		ChargedMicros int64 `json:"chargedMicros"`
		BalanceMicros int64 `json:"balanceMicros"`
	} `json:"credit"`
}

// CartCheckout orders a cart; idemKey makes a retry return the same order.
func (c *Client) CartCheckout(ctx context.Context, idemKey string, in CartCheckoutInput) (*CartResult, error) {
	var out CartResult
	if err := c.do(ctx, http.MethodPost, c.orgPath("cart", "checkout"), nil, in, &out, requestOpts{idemKey: idemKey}); err != nil {
		return nil, err
	}
	return &out, nil
}
