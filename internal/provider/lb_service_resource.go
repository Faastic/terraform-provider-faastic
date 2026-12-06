// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/Faastic/terraform-provider-faastic/internal/client"
)

func init() { registerResource(NewLBServiceResource) }

var (
	_ resource.Resource                   = (*lbServiceResource)(nil)
	_ resource.ResourceWithConfigure      = (*lbServiceResource)(nil)
	_ resource.ResourceWithImportState    = (*lbServiceResource)(nil)
	_ resource.ResourceWithValidateConfig = (*lbServiceResource)(nil)
)

// lbPathRe and lbStatusRe mirror the platform's checks (lb/model.ts).
var (
	lbPathRe   = regexp.MustCompile(`^/[A-Za-z0-9._~!$&'()*+,;=:@%/-]{0,200}$`)
	lbStatusRe = regexp.MustCompile(`^(\d{3}|[1-5]xx(-[1-5]xx)?)$`)
)

// acmePort is reserved on every load balancer for certificate issuance.
const acmePort = 8402

// NewLBServiceResource returns the faastic_load_balancer_service resource.
func NewLBServiceResource() resource.Resource { return &lbServiceResource{} }

type lbServiceResource struct{ pd *providerData }

type lbServiceModel struct {
	ID              types.String `tfsdk:"id"`
	LoadBalancerID  types.String `tfsdk:"load_balancer_id"`
	Protocol        types.String `tfsdk:"protocol"`
	ListenPort      types.Int64  `tfsdk:"listen_port"`
	DestinationPort types.Int64  `tfsdk:"destination_port"`
	HTTPRedirect    types.Bool   `tfsdk:"http_redirect"`
	StickySessions  types.Bool   `tfsdk:"sticky_sessions"`
	ProxyProtocol   types.Bool   `tfsdk:"proxy_protocol"`
	HealthCheck     types.Object `tfsdk:"health_check"`
	CertificateIDs  types.Set    `tfsdk:"certificate_ids"`
}

type lbHealthCheckModel struct {
	Protocol     types.String `tfsdk:"protocol"`
	Path         types.String `tfsdk:"path"`
	Interval     types.Int64  `tfsdk:"interval"`
	Timeout      types.Int64  `tfsdk:"timeout"`
	Retries      types.Int64  `tfsdk:"retries"`
	ExpectStatus types.String `tfsdk:"expect_status"`
}

var lbHealthCheckAttrTypes = map[string]attr.Type{
	"protocol":      types.StringType,
	"path":          types.StringType,
	"interval":      types.Int64Type,
	"timeout":       types.Int64Type,
	"retries":       types.Int64Type,
	"expect_status": types.StringType,
}

func (r *lbServiceResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_load_balancer_service"
}

func (r *lbServiceResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A listener (\"service\") on an existing load balancer: a protocol and port it accepts, " +
			"the port on the targets it forwards to, and a health check. Free.\n\n" +
			"Works on any load balancer of the organization, including one on a subscription. The platform " +
			"pushes every change to the load balancer in the background; `data.faastic_load_balancer` shows " +
			"`in_sync` and `apply_error`.\n\n" +
			"Listeners that Kubernetes created on a cluster's load balancer are managed by the cluster and are " +
			"never changed by Terraform: importing one fails.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed: true, MarkdownDescription: "Listener UUID.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"load_balancer_id": schema.StringAttribute{
				Required: true, MarkdownDescription: "UUID of the load balancer (its service id).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{uuidValidator()},
			},
			"protocol": schema.StringAttribute{
				Required: true, MarkdownDescription: "`http`, `https` (TLS ends on the load balancer) or `tcp`.",
				Validators: []validator.String{stringvalidator.OneOf("http", "https", "tcp")},
			},
			"listen_port": schema.Int64Attribute{
				Required: true, MarkdownDescription: fmt.Sprintf("Port the load balancer listens on, unique per load balancer. %d is reserved.", acmePort),
				Validators: []validator.Int64{int64validator.Between(1, 65535), int64validator.NoneOf(acmePort)},
			},
			"destination_port": schema.Int64Attribute{
				Optional: true, Computed: true, MarkdownDescription: "Port on the targets. Default: `listen_port`.",
				Validators:    []validator.Int64{int64validator.Between(1, 65535)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"http_redirect": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "`https` only: also answer on port 80 with a redirect to HTTPS. Port 80 must be free.",
			},
			"sticky_sessions": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "Send a client to the same target every time.",
			},
			"proxy_protocol": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "Pass the client address to the targets with the PROXY protocol (the targets must expect it).",
			},
			"health_check": schema.SingleNestedAttribute{
				Optional: true, Computed: true,
				MarkdownDescription: "How targets are checked. Unset: the platform's default (HTTP `GET /` every 10 s for " +
					"`http`/`https`, a TCP connect for `tcp`; 5 s timeout, 3 retries).",
				Attributes: map[string]schema.Attribute{
					"protocol": schema.StringAttribute{
						Optional: true, Computed: true, MarkdownDescription: "`http` or `tcp`. Default: `tcp` for a `tcp` listener, else `http`.",
						Validators: []validator.String{stringvalidator.OneOf("http", "tcp")},
					},
					"path": schema.StringAttribute{
						Optional: true, Computed: true, MarkdownDescription: "HTTP checks: path to request, starting with `/`. Default `/`.",
						Validators: []validator.String{stringvalidator.RegexMatches(lbPathRe, "must start with / and contain no spaces or double quotes")},
					},
					"interval": schema.Int64Attribute{
						Optional: true, Computed: true, MarkdownDescription: "Seconds between checks, 2-60. Default 10.",
						Validators: []validator.Int64{int64validator.Between(2, 60)},
					},
					"timeout": schema.Int64Attribute{
						Optional: true, Computed: true, MarkdownDescription: "Seconds before a check fails, 1-30. Default 5.",
						Validators: []validator.Int64{int64validator.Between(1, 30)},
					},
					"retries": schema.Int64Attribute{
						Optional: true, Computed: true, MarkdownDescription: "Failed checks before a target is taken out, 1-10. Default 3.",
						Validators: []validator.Int64{int64validator.Between(1, 10)},
					},
					"expect_status": schema.StringAttribute{
						Optional: true, Computed: true,
						MarkdownDescription: "HTTP checks: the healthy answer, a code (`200`) or a class (`2xx`, `2xx-3xx`). Unset: any 2xx or 3xx.",
						Validators:          []validator.String{stringvalidator.RegexMatches(lbStatusRe, "must be a code like 200 or a class like 2xx or 2xx-3xx")},
					},
				},
			},
			"certificate_ids": schema.SetAttribute{
				Optional: true, Computed: true, ElementType: types.StringType,
				MarkdownDescription: "`https` only, required there: UUIDs of `faastic_load_balancer_certificate`s to serve (up to the plan's limit).",
			},
		},
	}
}

func (r *lbServiceResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m lbServiceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || m.Protocol.IsUnknown() {
		return
	}
	https := m.Protocol.ValueString() == "https"
	if !https && m.HTTPRedirect.ValueBool() {
		resp.Diagnostics.AddAttributeError(path.Root("http_redirect"), "http_redirect needs https", "Only an https listener can redirect port 80.")
	}
	if !https && !m.CertificateIDs.IsNull() && !m.CertificateIDs.IsUnknown() && len(m.CertificateIDs.Elements()) > 0 {
		resp.Diagnostics.AddAttributeError(path.Root("certificate_ids"), "certificate_ids needs https", "Certificates are served by https listeners only.")
	}
	if !m.HealthCheck.IsNull() && !m.HealthCheck.IsUnknown() {
		var hc lbHealthCheckModel
		resp.Diagnostics.Append(m.HealthCheck.As(ctx, &hc, basetypes.ObjectAsOptions{UnhandledUnknownAsEmpty: true})...)
		hcProto := hc.Protocol.ValueString()
		if hc.Protocol.IsNull() && m.Protocol.ValueString() == "tcp" {
			hcProto = "tcp"
		}
		if hcProto == "tcp" && (!hc.Path.IsNull() || !hc.ExpectStatus.IsNull()) {
			resp.Diagnostics.AddAttributeError(path.Root("health_check"), "path and expect_status need an HTTP check",
				"A TCP health check only connects; set health_check.protocol = \"http\" to use path or expect_status.")
		}
	}
	if https && m.CertificateIDs.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("certificate_ids"), "certificate_ids required", "An https listener needs at least one certificate.")
	}
}

func (r *lbServiceResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.pd = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

// lbServiceInput builds the API body from the plan; unknown computed
// values are left out so the API keeps or derives them.
func lbServiceInput(ctx context.Context, m lbServiceModel) (client.LBServiceInput, error) {
	in := client.LBServiceInput{
		Protocol:       m.Protocol.ValueString(),
		ListenPort:     m.ListenPort.ValueInt64(),
		HTTPRedirect:   m.HTTPRedirect.ValueBoolPointer(),
		StickySessions: m.StickySessions.ValueBoolPointer(),
		ProxyProtocol:  m.ProxyProtocol.ValueBoolPointer(),
	}
	if !m.DestinationPort.IsNull() && !m.DestinationPort.IsUnknown() {
		in.DestinationPort = m.DestinationPort.ValueInt64()
	}
	if !m.HealthCheck.IsNull() && !m.HealthCheck.IsUnknown() {
		var hc lbHealthCheckModel
		if d := m.HealthCheck.As(ctx, &hc, basetypes.ObjectAsOptions{UnhandledUnknownAsEmpty: true}); d.HasError() {
			return in, errFromDiags(d)
		}
		in.HealthCheck = &client.LBHealthCheck{
			Protocol: stringOr(hc.Protocol, ""), Path: stringOr(hc.Path, ""), ExpectStatus: stringOr(hc.ExpectStatus, ""),
			IntervalS: int64Or(hc.Interval, 0), TimeoutS: int64Or(hc.Timeout, 0), Retries: int64Or(hc.Retries, 0),
		}
	}
	if !m.CertificateIDs.IsNull() && !m.CertificateIDs.IsUnknown() {
		var ids []string
		if d := m.CertificateIDs.ElementsAs(ctx, &ids, false); d.HasError() {
			return in, errFromDiags(d)
		}
		in.CertificateIDs = ids
	}
	return in, nil
}

// fillLBService copies a listener into m.
func fillLBService(lbID string, s *client.LBService, m *lbServiceModel) {
	m.ID = types.StringValue(strings.ToLower(s.ID))
	m.LoadBalancerID = types.StringValue(strings.ToLower(lbID))
	m.Protocol = types.StringValue(s.Protocol)
	m.ListenPort = types.Int64Value(s.ListenPort)
	m.DestinationPort = types.Int64Value(s.DestinationPort)
	m.HTTPRedirect = types.BoolValue(s.HTTPRedirect)
	m.StickySessions = types.BoolValue(s.StickySessions)
	m.ProxyProtocol = types.BoolValue(s.ProxyProtocol)
	hc := s.HealthCheck
	m.HealthCheck = types.ObjectValueMust(lbHealthCheckAttrTypes, map[string]attr.Value{
		"protocol": types.StringValue(hc.Protocol), "path": stringOrNull(hc.Path),
		"interval": types.Int64Value(hc.IntervalS), "timeout": types.Int64Value(hc.TimeoutS), "retries": types.Int64Value(hc.Retries),
		"expect_status": stringOrNull(hc.ExpectStatus),
	})
	ids := make([]attr.Value, 0, len(s.CertificateIDs))
	for _, id := range s.CertificateIDs {
		ids = append(ids, types.StringValue(strings.ToLower(id)))
	}
	m.CertificateIDs = types.SetValueMust(types.StringType, ids)
}

func findLBService(lb *client.LoadBalancer, match func(*client.LBService) bool) *client.LBService {
	for i := range lb.Services {
		if match(&lb.Services[i]) {
			return &lb.Services[i]
		}
	}
	return nil
}

// managedListenerError is the refusal for a Kubernetes-owned listener.
func managedListenerError(s *client.LBService) (string, string) {
	return "Listener managed by Kubernetes",
		fmt.Sprintf("Listener %s (port %d) was created by Kubernetes (%s); the cluster is its source of truth and "+
			"Terraform never changes it. Change the Kubernetes Service instead, and remove this resource from "+
			"the configuration (a removed block with destroy = false).", s.ID, s.ListenPort, s.ManagedBy)
}

func (r *lbServiceResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan lbServiceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	in, err := lbServiceInput(ctx, plan)
	if err != nil {
		resp.Diagnostics.AddError("Invalid configuration", err.Error())
		return
	}
	lbID := plan.LoadBalancerID.ValueString()
	unlock := r.pd.locks.Lock("lb:" + strings.ToLower(lbID))
	defer unlock()
	lb, err := r.pd.client.AddLBService(ctx, lbID, in)
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("add listener on port %d to load balancer %s", in.ListenPort, lbID), "faastic_load_balancer_service", err)
		return
	}
	s := findLBService(lb, func(s *client.LBService) bool { return s.ListenPort == in.ListenPort })
	if s == nil {
		resp.Diagnostics.AddError("Listener not found after create",
			fmt.Sprintf("The API accepted the listener on port %d but did not return it. Import it with %s/<listener_uuid>.", in.ListenPort, lbID))
		return
	}
	fillLBService(lbID, s, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *lbServiceResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var st lbServiceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	lbID := st.LoadBalancerID.ValueString()
	lb, err := r.pd.client.GetLoadBalancer(ctx, lbID)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "read load balancer "+lbID, "faastic_load_balancer_service", err)
		return
	}
	s := findLBService(lb, func(s *client.LBService) bool { return strings.EqualFold(s.ID, st.ID.ValueString()) })
	if s == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	if s.ManagedBy != "" {
		summary, detail := managedListenerError(s)
		resp.Diagnostics.AddError(summary, detail)
		return
	}
	fillLBService(lbID, s, &st)
	resp.Diagnostics.Append(resp.State.Set(ctx, st)...)
}

func (r *lbServiceResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, st lbServiceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	in, err := lbServiceInput(ctx, plan)
	if err != nil {
		resp.Diagnostics.AddError("Invalid configuration", err.Error())
		return
	}
	lbID, id := st.LoadBalancerID.ValueString(), st.ID.ValueString()
	unlock := r.pd.locks.Lock("lb:" + strings.ToLower(lbID))
	defer unlock()
	lb, err := r.pd.client.UpdateLBService(ctx, lbID, id, in)
	if err != nil {
		if managedRefusal(&resp.Diagnostics, id, err) {
			return
		}
		addAPIError(&resp.Diagnostics, "change listener "+id, "faastic_load_balancer_service", err)
		return
	}
	s := findLBService(lb, func(s *client.LBService) bool { return strings.EqualFold(s.ID, id) })
	if s == nil {
		resp.Diagnostics.AddError("Listener gone", "Listener "+id+" disappeared while it was being changed.")
		return
	}
	fillLBService(lbID, s, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *lbServiceResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var st lbServiceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	lbID := st.LoadBalancerID.ValueString()
	unlock := r.pd.locks.Lock("lb:" + strings.ToLower(lbID))
	defer unlock()
	if err := r.pd.client.DeleteLBService(ctx, lbID, st.ID.ValueString()); err != nil && !client.IsNotFound(err) {
		if managedRefusal(&resp.Diagnostics, st.ID.ValueString(), err) {
			return
		}
		addAPIError(&resp.Diagnostics, "remove listener "+st.ID.ValueString(), "faastic_load_balancer_service", err)
	}
}

func (r *lbServiceResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts, err := parseImportID("faastic_load_balancer_service", req.ID, 2)
	if err != nil {
		addImportIDError(&resp.Diagnostics, "faastic_load_balancer_service", req.ID, err)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("load_balancer_id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[1])...)
}

// managedRefusal turns the API's 409 managed_by_kubernetes (platform PR #136) into the same error a read
// gives: the listener became Kubernetes-owned after it was read.
func managedRefusal(diags *diag.Diagnostics, id string, err error) bool {
	var ae *client.APIError
	if !errors.As(err, &ae) || !ae.HasCode(client.CodeManagedByKubernetes) {
		return false
	}
	diags.AddError("Listener managed by Kubernetes",
		"The API refused to change listener "+id+": Kubernetes owns it and the cluster is its source of truth. Change the "+
			"Kubernetes Service instead, and remove this resource from the configuration (a removed block with destroy = false).")
	return true
}
