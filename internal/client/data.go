// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"context"
	"net/http"
	"net/url"
)

// Managed PostgreSQL, MySQL, Valkey and S3: /orgs/{org}/services/{id}/data.
// One API for all engines; S3 users are access keys and S3 databases are
// buckets.

// DataPlan is the instance's size.
type DataPlan struct {
	VCPU   int64 `json:"vcpu"`
	RAMMb  int64 `json:"ramMb"`
	DiskGb int64 `json:"diskGb"`
}

// DataNetwork is the private network an instance is on.
type DataNetwork struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	CIDR string `json:"cidr"`
}

// DataEndpoints are the instance's addresses.
type DataEndpoints struct {
	Private *struct {
		Address string      `json:"address"`
		Network DataNetwork `json:"network"`
	} `json:"private"`
	Public *struct {
		Address string `json:"address"`
	} `json:"public"`
	IPv4  string  `json:"ipv4"`
	Ports []int64 `json:"ports"`
}

// DataPublicAccess is who may connect on the public address.
type DataPublicAccess struct {
	Enabled        bool     `json:"enabled"`
	Allowlist      []string `json:"allowlist"`
	AllowAnySource bool     `json:"allowAnySource"`
}

// DataMaintenance is the weekly 60-minute window (Europe/Brussels).
type DataMaintenance struct {
	DayOfWeek int64 `json:"dayOfWeek"`
	Hour      int64 `json:"hour"`
}

// DataBackupSettings is the daily backup hour and retention.
type DataBackupSettings struct {
	Hour      int64 `json:"hour"`
	KeepDaily int64 `json:"keepDaily"`
}

// DataUser is a user (S3: an access key) of an instance.
type DataUser struct {
	Name        string         `json:"name"`
	Role        string         `json:"role"`
	Scope       map[string]any `json:"scope"`
	AccessKeyID string         `json:"accessKeyId"`
}

// DataInstance is GET /services/{id}/data.
type DataInstance struct {
	ServiceID      string             `json:"serviceId"`
	ProductID      string             `json:"productId"`
	Label          string             `json:"label"`
	Engine         string             `json:"engine"` // postgres | mysql | valkey | garage (S3)
	Version        string             `json:"version"`
	Versions       []string           `json:"versions"`
	State          string             `json:"state"`
	Mode           string             `json:"mode"`
	Plan           DataPlan           `json:"plan"`
	Region         string             `json:"region"`
	Endpoints      DataEndpoints      `json:"endpoints"`
	AdminUser      string             `json:"adminUser"`
	Parameters     map[string]any     `json:"parameters"`
	PublicAccess   DataPublicAccess   `json:"publicAccess"`
	Maintenance    DataMaintenance    `json:"maintenance"`
	EngineVersion  string             `json:"engineVersion"`
	BackupSettings DataBackupSettings `json:"backupSettings"`
	Users          []DataUser         `json:"users"`
	InSync         bool               `json:"inSync"`
	ApplyError     string             `json:"applyError"`
	CAAvailable    bool               `json:"caAvailable"`
}

// DataStateFailed and DataStateAvailable are the instance states the
// provider waits for.
const (
	DataStateAvailable    = "available"
	DataStateFailed       = "failed"
	DataStateProvisioning = "provisioning"
)

func (c *Client) dataPath(serviceID string, rest ...string) string {
	return c.orgPath(append([]string{"services", serviceID, "data"}, rest...)...)
}

func (c *Client) GetDataInstance(ctx context.Context, serviceID string) (*DataInstance, error) {
	var out DataInstance
	if err := c.Do(ctx, http.MethodGet, c.dataPath(serviceID), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) SetDataPublicAccess(ctx context.Context, serviceID string, in DataPublicAccess) (*DataInstance, error) {
	if in.Allowlist == nil {
		in.Allowlist = []string{}
	}
	var out DataInstance
	return &out, c.Do(ctx, http.MethodPut, c.dataPath(serviceID, "public-access"), nil, in, &out)
}

func (c *Client) SetDataMaintenance(ctx context.Context, serviceID string, in DataMaintenance) (*DataInstance, error) {
	var out DataInstance
	return &out, c.Do(ctx, http.MethodPut, c.dataPath(serviceID, "maintenance"), nil, in, &out)
}

func (c *Client) SetDataBackupSettings(ctx context.Context, serviceID string, in DataBackupSettings) (*DataInstance, error) {
	var out DataInstance
	return &out, c.Do(ctx, http.MethodPut, c.dataPath(serviceID, "backup-settings"), nil, in, &out)
}

// SetDataParameters changes engine parameters; a nil value resets one to
// the plan default.
func (c *Client) SetDataParameters(ctx context.Context, serviceID string, params map[string]any) (*DataInstance, error) {
	var out DataInstance
	return &out, c.Do(ctx, http.MethodPatch, c.dataPath(serviceID, "parameters"), nil, params, &out)
}

// DataStorage is GET /services/{id}/data/storage.
type DataStorage struct {
	BaseGb    int64  `json:"baseGb"`
	ExtraGb   int64  `json:"extraGb"`
	TotalGb   int64  `json:"totalGb"`
	UnitGb    *int64 `json:"unitGb"`
	MaxUnits  int64  `json:"maxUnits"`
	UsedUnits int64  `json:"usedUnits"`
	MaxDiskGb int64  `json:"maxDiskGb"`
}

func (c *Client) GetDataStorage(ctx context.Context, serviceID string) (*DataStorage, error) {
	var out DataStorage
	if err := c.Do(ctx, http.MethodGet, c.dataPath(serviceID, "storage"), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// AddDataStorage grows the disk by units of DataStorage.UnitGb. It cannot
// shrink.
func (c *Client) AddDataStorage(ctx context.Context, serviceID string, units int64) (*DataStorage, error) {
	var out DataStorage
	if err := c.Do(ctx, http.MethodPost, c.dataPath(serviceID, "storage"), nil, map[string]int64{"units": units}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DataCredential is a password or secret the API returns once.
type DataCredential struct {
	User        DataUser `json:"user"`
	Secret      string   `json:"secret"`
	AccessKeyID string   `json:"accessKeyId"`
}

// DataUserInput is the body of POST …/data/users.
type DataUserInput struct {
	Name  string         `json:"name"`
	Role  string         `json:"role"`
	Scope map[string]any `json:"scope,omitempty"`
}

func (c *Client) CreateDataUser(ctx context.Context, serviceID string, in DataUserInput) (*DataCredential, error) {
	var out DataCredential
	if err := c.Do(ctx, http.MethodPost, c.dataPath(serviceID, "users"), nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) RotateDataUser(ctx context.Context, serviceID, name string) (*DataCredential, error) {
	var out DataCredential
	if err := c.Do(ctx, http.MethodPost, c.dataPath(serviceID, "users", url.PathEscape(name), "rotate"), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DeleteDataUser(ctx context.Context, serviceID, name string) error {
	return c.Do(ctx, http.MethodDelete, c.dataPath(serviceID, "users", url.PathEscape(name)), nil, nil, nil)
}

// DataDatabase is a database (S3: a bucket).
type DataDatabase struct {
	Name    string `json:"name"`
	Bytes   *int64 `json:"bytes"`
	Objects *int64 `json:"objects"`
}

// DataDatabaseInput is the body of POST …/data/databases; the quotas are
// for S3 buckets only.
type DataDatabaseInput struct {
	Name       string   `json:"name"`
	MaxSizeGb  *float64 `json:"maxSizeGb,omitempty"`
	MaxObjects *int64   `json:"maxObjects,omitempty"`
}

func (c *Client) ListDataDatabases(ctx context.Context, serviceID string) ([]DataDatabase, error) {
	var out []DataDatabase
	return out, c.Do(ctx, http.MethodGet, c.dataPath(serviceID, "databases"), nil, nil, &out)
}

func (c *Client) CreateDataDatabase(ctx context.Context, serviceID string, in DataDatabaseInput) ([]DataDatabase, error) {
	var out []DataDatabase
	return out, c.Do(ctx, http.MethodPost, c.dataPath(serviceID, "databases"), nil, in, &out)
}

func (c *Client) DeleteDataDatabase(ctx context.Context, serviceID, name string) error {
	return c.Do(ctx, http.MethodDelete, c.dataPath(serviceID, "databases", url.PathEscape(name)), nil, nil, nil)
}

// DataAdminCredentials is the admin user and its password (S3: the admin
// access key and secret).
type DataAdminCredentials struct {
	User   string `json:"user"`
	Secret string `json:"secret"`
}

func (c *Client) GetDataAdminCredentials(ctx context.Context, serviceID string) (*DataAdminCredentials, error) {
	var out DataAdminCredentials
	if err := c.Do(ctx, http.MethodGet, c.dataPath(serviceID, "instance-credentials"), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DataConnectionLine is one ready-made URI or command; PASSWORD is a
// placeholder.
type DataConnectionLine struct {
	Label  string `json:"label"`
	Value  string `json:"value"`
	Secret bool   `json:"secret"`
}

// DataConnectionInfo is how to reach one endpoint.
type DataConnectionInfo struct {
	Host  string               `json:"host"`
	Port  int64                `json:"port"`
	Lines []DataConnectionLine `json:"lines"`
	Notes []string             `json:"notes"`
}

// DataConnection is GET /services/{id}/data/connection.
type DataConnection struct {
	Private *DataConnectionInfo `json:"private"`
	Public  *DataConnectionInfo `json:"public"`
	CAPem   string              `json:"caPem"`
}

func (c *Client) GetDataConnection(ctx context.Context, serviceID string) (*DataConnection, error) {
	var out DataConnection
	if err := c.Do(ctx, http.MethodGet, c.dataPath(serviceID, "connection"), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
