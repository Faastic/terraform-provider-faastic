// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

// Package provider implements the Terraform / OpenTofu provider for Faastic.
package provider

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/ephemeral"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Faastic/terraform-provider-faastic/internal/client"
)

// Environment variables the provider reads.
const (
	envToken        = "FAASTIC_TOKEN"
	envEndpoint     = "FAASTIC_ENDPOINT"
	envPollInterval = "FAASTIC_TF_POLL_INTERVAL" // undocumented, tests only

	defaultEndpoint     = "https://api.faastic.com"
	defaultMaxRetries   = 3
	defaultPollInterval = 3 * time.Second
	minPollInterval     = 100 * time.Millisecond

	providerTypeName = "faastic"
	providerSource   = "faastic/faastic"
	repositoryURL    = "https://github.com/Faastic/terraform-provider-faastic"
)

// tokenRe is the shape of a Faastic API token: fst_ and base62 characters.
var tokenRe = regexp.MustCompile(`^fst_[A-Za-z0-9]{20,128}$`)

// Registration without merge conflicts: every resource and data source file
// registers its constructor in an init() function; this file is never edited
// to add one.
var (
	resourceFactories   []func() resource.Resource
	dataSourceFactories []func() datasource.DataSource
)

// registerResource adds a resource constructor; call it from an init().
func registerResource(f func() resource.Resource) {
	resourceFactories = append(resourceFactories, f)
}

// registerDataSource adds a data source constructor; call it from an init().
func registerDataSource(f func() datasource.DataSource) {
	dataSourceFactories = append(dataSourceFactories, f)
}

var (
	_ provider.Provider                       = (*faasticProvider)(nil)
	_ provider.ProviderWithEphemeralResources = (*faasticProvider)(nil)
)

type faasticProvider struct {
	version string
}

// providerModel is the provider block.
type providerModel struct {
	Token          types.String `tfsdk:"token"`
	Endpoint       types.String `tfsdk:"endpoint"`
	OrganizationID types.String `tfsdk:"organization_id"`
	MaxRetries     types.Int64  `tfsdk:"max_retries"`
}

// New returns the provider constructor; version is set by the release build.
func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &faasticProvider{version: version}
	}
}

func (p *faasticProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = providerTypeName
	resp.Version = p.version
}

func (p *faasticProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manage [Faastic](https://faastic.com) projects, DNS, private networks, firewalls " +
			"and registry contacts through the Faastic public API. The portal, the API and MCP cover the same platform.",
		Attributes: map[string]schema.Attribute{
			"token": schema.StringAttribute{
				Optional:  true,
				Sensitive: true,
				MarkdownDescription: "Faastic API token (`fst_…`), created in the portal under Settings → API tokens. " +
					"Falls back to the environment variable `FAASTIC_TOKEN`.",
			},
			"endpoint": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "Base URL of the API, without `/v1`. Falls back to the environment variable " +
					"`FAASTIC_ENDPOINT`, then `" + defaultEndpoint + "`. Set it for a reseller brand's API host or a test stack.",
			},
			"organization_id": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "The organization the token must belong to. A token is bound to one organization; the " +
					"provider reads it from the token. When set, the provider refuses to configure if the token belongs " +
					"to another organization (a guard against applying with the wrong token).",
			},
			"max_retries": schema.Int64Attribute{
				Optional: true,
				MarkdownDescription: fmt.Sprintf("How often a request is retried after HTTP 429, 502, 503 or 504, with "+
					"backoff and honouring `Retry-After` up to 30 seconds. Default %d. A write that may have reached "+
					"the API is never repeated.", defaultMaxRetries),
				Validators: []validator.Int64{int64validator.Between(0, 10)},
			},
		},
	}
}

func (p *faasticProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var cfg providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// 1. Unknown values cannot configure a client.
	const unknownDetail = "The value must be known when the provider is configured; set it statically or through the environment."
	for name, unknown := range map[string]bool{
		"token":           cfg.Token.IsUnknown(),
		"endpoint":        cfg.Endpoint.IsUnknown(),
		"organization_id": cfg.OrganizationID.IsUnknown(),
		"max_retries":     cfg.MaxRetries.IsUnknown(),
	} {
		if unknown {
			resp.Diagnostics.AddAttributeError(path.Root(name), "Unknown Faastic provider configuration", unknownDetail)
		}
	}
	if resp.Diagnostics.HasError() {
		return
	}

	// 2. Token: configuration, then environment. Never echoed.
	token := cfg.Token.ValueString()
	if cfg.Token.IsNull() {
		token = os.Getenv(envToken)
	}
	switch {
	case token == "":
		resp.Diagnostics.AddAttributeError(path.Root("token"), "Missing Faastic API token",
			"Set token in the provider block or the environment variable "+envToken+" to a Faastic API token (fst_…). "+
				"Create one in the portal under Settings → API tokens, with read and write access.")
		return
	case !tokenRe.MatchString(token):
		resp.Diagnostics.AddAttributeError(path.Root("token"), "Malformed Faastic API token",
			"A Faastic API token is fst_ followed by letters and digits. The value is not shown.")
		return
	}

	// 3. Endpoint: configuration, then environment, then production.
	rawEndpoint := cfg.Endpoint.ValueString()
	if cfg.Endpoint.IsNull() {
		rawEndpoint = os.Getenv(envEndpoint)
	}
	if rawEndpoint == "" {
		rawEndpoint = defaultEndpoint
	}
	endpoint, msg := normalizeEndpoint(rawEndpoint)
	if msg != "" {
		resp.Diagnostics.AddAttributeError(path.Root("endpoint"), "Invalid Faastic endpoint", msg)
		return
	}

	// 4. The client, with a log adapter that masks the token on the context
	// of every call (a mask set here would not reach later calls).
	retries := int64Or(cfg.MaxRetries, defaultMaxRetries)
	c, err := client.New(client.Config{
		Endpoint: endpoint,
		Token:    token,
		UserAgent: fmt.Sprintf("terraform-provider-faastic/%s terraform/%s (+%s)",
			p.version, req.TerraformVersion, repositoryURL),
		MaxAttempts: int(retries) + 1,
		Logf:        newLogf(token),
	})
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("endpoint"), "Invalid Faastic endpoint", err.Error())
		return
	}

	// 5. Whoami: the organization the token is bound to.
	info, err := c.WhoAmI(ctx)
	if err != nil {
		addAPIError(&resp.Diagnostics, "check the API token", "", err)
		return
	}
	if info.OrganizationID == "" {
		resp.Diagnostics.AddError("Faastic API token not usable",
			fmt.Sprintf("%s/v1/api-token did not name the token's organization. Use an organization API token.", endpoint))
		return
	}
	if want := cfg.OrganizationID.ValueString(); want != "" && !strings.EqualFold(want, info.OrganizationID) {
		resp.Diagnostics.AddAttributeError(path.Root("organization_id"), "Token belongs to another organization",
			fmt.Sprintf("organization_id is %s, but the API token belongs to organization %s (%s). Use a token of "+
				"organization %s, or correct organization_id.", want, info.OrganizationID, info.OrganizationName, want))
		return
	}
	if info.Scope == "read" {
		resp.Diagnostics.AddWarning("Read-only API token",
			"The API token can only read. Data sources and plans work; every create, update and delete is refused. "+
				"Create a token with read and write access to apply changes.")
	}
	c.SetOrganization(info.OrganizationID)

	pd := newProviderData(c, endpoint, info, pollIntervalFromEnv())
	resp.ResourceData = pd
	resp.DataSourceData = pd
	resp.EphemeralResourceData = pd
}

func (p *faasticProvider) Resources(_ context.Context) []func() resource.Resource {
	return append([]func() resource.Resource(nil), resourceFactories...)
}

func (p *faasticProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return append([]func() datasource.DataSource(nil), dataSourceFactories...)
}

func (p *faasticProvider) EphemeralResources(_ context.Context) []func() ephemeral.EphemeralResource {
	return append([]func() ephemeral.EphemeralResource(nil), ephemeralFactories...)
}

// tokenAnywhereRe finds a Faastic API token inside a longer value.
var tokenAnywhereRe = regexp.MustCompile(`fst_[A-Za-z0-9]{20,}`)

// normalizeEndpoint trims one trailing slash and checks the URL. The message
// is empty when the endpoint is acceptable.
//
// A refused value is never quoted, and neither is the url.Parse error (it
// repeats the whole URL): the value may be an API token put into the wrong
// variable, or carry credentials in its userinfo or query, and the message is
// shown on the terminal and logged. A message names at most scheme://host[:port].
func normalizeEndpoint(raw string) (string, string) {
	const notShown = " The value is not shown, because it may hold a credential."
	if tokenAnywhereRe.MatchString(raw) {
		return "", "The endpoint holds a Faastic API token. Put the token in token (or " + envToken + ") and set the " +
			"endpoint to a base URL such as " + defaultEndpoint + "." + notShown
	}
	ep := strings.TrimSuffix(raw, "/")
	u, err := url.Parse(ep)
	if err != nil {
		return "", "The endpoint is not a valid URL; use a base URL such as " + defaultEndpoint + "." + notShown
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", "The endpoint must start with https:// (or http:// for localhost)." + notShown
	}
	if u.Host == "" || u.Hostname() == "" {
		return "", "The endpoint has no host; use a base URL such as " + defaultEndpoint + "." + notShown
	}
	shown := u.Scheme + "://" + u.Host
	if u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil || u.Opaque != "" {
		return "", fmt.Sprintf("The endpoint for %s must be a base URL such as %s, without a path (also not /v1), "+
			"query, fragment or credentials. Only its scheme and host are shown.", shown, defaultEndpoint)
	}
	if u.Scheme == "http" && !isLocalHost(u.Hostname()) {
		return "", fmt.Sprintf("The endpoint %s uses plain http: a token must not be sent over plain HTTP. Use "+
			"https://, or http:// only for localhost, 127.0.0.1 or ::1.", shown)
	}
	return ep, ""
}

func isLocalHost(h string) bool {
	return strings.EqualFold(h, "localhost") || h == "127.0.0.1" || h == "::1"
}

// pollIntervalFromEnv reads FAASTIC_TF_POLL_INTERVAL (a Go duration of at
// least 100ms); 3 seconds otherwise.
func pollIntervalFromEnv() time.Duration {
	if v := os.Getenv(envPollInterval); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d >= minPollInterval {
			return d
		}
	}
	return defaultPollInterval
}
