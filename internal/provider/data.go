// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/Faastic/terraform-provider-faastic/internal/client"
)

// providerData is what Configure hands to every resource and data source.
type providerData struct {
	client *client.Client
	// endpoint is the base URL without a trailing slash.
	endpoint string
	// token is what GET /v1/api-token said about the token.
	token *client.TokenInfo
	// pollInterval is the interval of every wait.
	pollInterval time.Duration
	// locks serialises read-modify-write operations on one object within
	// this provider process (keys "firewall:<id>", "network:<id>").
	locks *keyedMutex

	catalogMu sync.Mutex
	catalog   *client.Catalog
}

func newProviderData(c *client.Client, endpoint string, token *client.TokenInfo, poll time.Duration) *providerData {
	if poll <= 0 {
		poll = defaultPollInterval
	}
	return &providerData{client: c, endpoint: endpoint, token: token, pollInterval: poll, locks: newKeyedMutex()}
}

// getCatalog returns the public catalog, read once per provider process. A
// failed read is not cached.
func (pd *providerData) getCatalog(ctx context.Context) (*client.Catalog, error) {
	pd.catalogMu.Lock()
	defer pd.catalogMu.Unlock()
	if pd.catalog != nil {
		return pd.catalog, nil
	}
	cat, err := pd.client.GetCatalog(ctx)
	if err != nil {
		return nil, err
	}
	pd.catalog = cat
	return cat, nil
}

// providerDataFrom is the common body of every resource's and data source's
// Configure: nil (provider not configured yet, as during validation) is
// returned silently; any other type is an error.
func providerDataFrom(data any, diags *diag.Diagnostics) *providerData {
	if data == nil {
		return nil
	}
	pd, ok := data.(*providerData)
	if !ok {
		diags.AddError("Unexpected provider data",
			fmt.Sprintf("Expected *providerData, got %T. This is a bug in the provider; please report it.", data))
		return nil
	}
	return pd
}

// newLogf returns the client's Logf adapter. The mask is set on the context
// of each call, because tflog.Mask* return a new context and a context
// derived in Configure does not reach later calls. The client passes only
// method, path, status, attempt, duration and code; the mask covers the case
// where the token shows up anyway.
func newLogf(token string) func(ctx context.Context, msg string, fields map[string]any) {
	return func(ctx context.Context, msg string, fields map[string]any) {
		if token != "" {
			ctx = tflog.MaskMessageStrings(ctx, token)
			ctx = tflog.MaskAllFieldValuesStrings(ctx, token)
		}
		tflog.Debug(ctx, msg, fields)
	}
}

// keyedMutex is a set of mutexes by key, created on first use.
type keyedMutex struct {
	mu sync.Mutex
	m  map[string]*sync.Mutex
}

func newKeyedMutex() *keyedMutex { return &keyedMutex{m: map[string]*sync.Mutex{}} }

// Lock locks key and returns its unlock function.
func (k *keyedMutex) Lock(key string) func() {
	k.mu.Lock()
	l, ok := k.m[key]
	if !ok {
		l = &sync.Mutex{}
		k.m[key] = l
	}
	k.mu.Unlock()
	l.Lock()
	return l.Unlock
}
