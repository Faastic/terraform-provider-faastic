// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/ephemeral"
	"github.com/hashicorp/terraform-plugin-framework/ephemeral/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Faastic/terraform-provider-faastic/internal/client"
)

// Ephemeral resources register like resources and data sources.
var ephemeralFactories []func() ephemeral.EphemeralResource

func registerEphemeral(f func() ephemeral.EphemeralResource) {
	ephemeralFactories = append(ephemeralFactories, f)
}

func init() { registerEphemeral(NewKubernetesKubeconfigEphemeral) }

var (
	_ ephemeral.EphemeralResource              = (*k8sKubeconfigEphemeral)(nil)
	_ ephemeral.EphemeralResourceWithConfigure = (*k8sKubeconfigEphemeral)(nil)
	_ ephemeral.EphemeralResourceWithClose     = (*k8sKubeconfigEphemeral)(nil)
)

// NewKubernetesKubeconfigEphemeral returns the faastic_kubernetes_kubeconfig
// ephemeral resource.
func NewKubernetesKubeconfigEphemeral() ephemeral.EphemeralResource { return &k8sKubeconfigEphemeral{} }

type k8sKubeconfigEphemeral struct{ pd *providerData }

type k8sKubeconfigModel struct {
	ClusterID            types.String `tfsdk:"cluster_id"`
	Role                 types.String `tfsdk:"role"`
	Hours                types.Int64  `tfsdk:"hours"`
	Name                 types.String `tfsdk:"name"`
	Kubeconfig           types.String `tfsdk:"kubeconfig"`
	Host                 types.String `tfsdk:"host"`
	Token                types.String `tfsdk:"token"`
	ClusterCACertificate types.String `tfsdk:"cluster_ca_certificate"`
	ExpiresAt            types.String `tfsdk:"expires_at"`
}

// privateKubeconfig keys the private data Close reads.
const privateKubeconfig = "kubeconfig"

func (e *k8sKubeconfigEphemeral) Metadata(_ context.Context, req ephemeral.MetadataRequest, resp *ephemeral.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_kubernetes_kubeconfig"
}

func (e *k8sKubeconfigEphemeral) Schema(_ context.Context, _ ephemeral.SchemaRequest, resp *ephemeral.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A short-lived kubeconfig for a `faastic_kubernetes_cluster`, to configure the `kubernetes` and `helm` " +
			"providers in the same configuration. Needs Terraform 1.10+ or OpenTofu 1.11+.\n\n" +
			"The credential is never stored in the plan or the state. Each run mints a fresh one (at most 24 hours: the " +
			"API's limit for tokens) and revokes it when Terraform is done with it. `cluster-admin` needs the owner or admin role.",
		Attributes: map[string]schema.Attribute{
			"cluster_id": schema.StringAttribute{Required: true, MarkdownDescription: "Id of the `faastic_kubernetes_cluster`.",
				Validators: []validator.String{uuidValidator()}},
			"role": schema.StringAttribute{Optional: true, MarkdownDescription: "`cluster-admin` (default) or `view`.",
				Validators: []validator.String{stringvalidator.OneOf("cluster-admin", "view")}},
			"hours": schema.Int64Attribute{Optional: true, MarkdownDescription: "Validity in hours, 1-24. Default 1.",
				Validators: []validator.Int64{int64validator.Between(1, 24)}},
			"name": schema.StringAttribute{Optional: true, MarkdownDescription: "Name in the portal's kubeconfig list. Default `terraform`.",
				Validators: []validator.String{stringvalidator.LengthBetween(1, 50)}},
			"kubeconfig":             schema.StringAttribute{Computed: true, Sensitive: true, MarkdownDescription: "The whole kubeconfig (YAML)."},
			"host":                   schema.StringAttribute{Computed: true, MarkdownDescription: "Kubernetes API URL."},
			"token":                  schema.StringAttribute{Computed: true, Sensitive: true, MarkdownDescription: "Bearer token."},
			"cluster_ca_certificate": schema.StringAttribute{Computed: true, MarkdownDescription: "PEM CA of the Kubernetes API."},
			"expires_at":             schema.StringAttribute{Computed: true, MarkdownDescription: "When the token stops working (RFC 3339)."},
		},
	}
}

func (e *k8sKubeconfigEphemeral) Configure(_ context.Context, req ephemeral.ConfigureRequest, resp *ephemeral.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	e.pd = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

func (e *k8sKubeconfigEphemeral) Open(ctx context.Context, req ephemeral.OpenRequest, resp *ephemeral.OpenResponse) {
	var m k8sKubeconfigModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	role, hours, name := firstNonEmpty(m.Role.ValueString(), "cluster-admin"), knownInt(m.Hours), firstNonEmpty(m.Name.ValueString(), "terraform")
	if hours == 0 {
		hours = 1
	}
	cid := strings.ToLower(m.ClusterID.ValueString())
	kc, err := e.pd.client.CreateK8sKubeconfig(ctx, cid, name, role, hours)
	if err != nil {
		addAPIError(&resp.Diagnostics, "create a kubeconfig for cluster "+cid, "faastic_kubernetes_kubeconfig", err)
		return
	}
	parts := parseKubeconfig(kc.Kubeconfig)
	m.Role, m.Hours, m.Name = types.StringValue(role), types.Int64Value(hours), types.StringValue(name)
	m.Kubeconfig, m.Host, m.Token = types.StringValue(kc.Kubeconfig), stringOrNull(parts.Server), stringOrNull(parts.Token)
	m.ClusterCACertificate, m.ExpiresAt = stringOrNull(parts.CAPem), stringOrNull(kc.ExpiresAt)
	resp.Diagnostics.Append(resp.Result.Set(ctx, m)...)
	resp.Diagnostics.Append(resp.Private.SetKey(ctx, privateKubeconfig, []byte(fmt.Sprintf(`{"cluster":%q,"id":%q}`, cid, kc.ID)))...)
	if t, err := time.Parse(time.RFC3339, kc.ExpiresAt); err == nil {
		resp.RenewAt = t.Add(-5 * time.Minute) // never used past its expiry
	}
}

// Close revokes the kubeconfig: Terraform is done with it.
func (e *k8sKubeconfigEphemeral) Close(ctx context.Context, req ephemeral.CloseRequest, resp *ephemeral.CloseResponse) {
	raw, d := req.Private.GetKey(ctx, privateKubeconfig)
	resp.Diagnostics.Append(d...)
	if len(raw) == 0 || e.pd == nil {
		return
	}
	var ref struct{ Cluster, ID string }
	if err := jsonUnmarshal(raw, &ref); err != nil || ref.ID == "" {
		return
	}
	if err := e.pd.client.RevokeK8sKubeconfig(ctx, ref.Cluster, ref.ID); err != nil && !isGone(err) {
		// The token expires anyway; a failed revoke is a warning, not a failed run.
		resp.Diagnostics.AddWarning("Kubeconfig not revoked", fmt.Sprintf("Revoking kubeconfig %s of cluster %s failed; it expires on its own. %v", ref.ID, ref.Cluster, err))
	}
}

func parseKubeconfig(kc string) client.KubeconfigParts { return client.ParseKubeconfig(kc) }

func jsonUnmarshal(b []byte, v any) error { return json.Unmarshal(b, v) }

// isGone is a 404, or a cluster that has been deleted.
func isGone(err error) bool { return client.IsNotFound(err) || isDeletedCluster(err) }
