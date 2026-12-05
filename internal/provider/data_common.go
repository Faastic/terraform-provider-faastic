// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Faastic/terraform-provider-faastic/internal/client"
)

// Shared by faastic_database and faastic_s3_storage (one API for every
// engine: /services/{id}/data).

// dataAccess is the public access part of a data service's model.
type dataAccess struct {
	PublicAccess   types.Bool `tfsdk:"public_access"`
	AllowedCIDRs   types.Set  `tfsdk:"allowed_cidrs"`
	AllowAnySource types.Bool `tfsdk:"allow_any_source"`
}

func dataAccessAttributes(a map[string]schema.Attribute, noun string) {
	a["public_access"] = schema.BoolAttribute{
		Optional: true, Computed: true,
		MarkdownDescription: "Expose the " + noun + " on its public address (TLS only). Off by default: reach it over " +
			"`network_id`. Unset: not managed.",
		PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
	}
	a["allowed_cidrs"] = schema.SetAttribute{
		Optional: true, Computed: true, ElementType: types.StringType,
		MarkdownDescription: "Source addresses or ranges (IPv4/IPv6 CIDR) allowed on the public address. Unset: not managed.",
		Validators:          []validator.Set{setvalidator.ValueStringsAre(cidrValidator())},
		PlanModifiers:       []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
	}
	a["allow_any_source"] = schema.BoolAttribute{
		Optional: true, Computed: true,
		MarkdownDescription: "Allow every source address on the public address (must be explicit). Unset: not managed.",
		PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
	}
	a["network_id"] = schema.StringAttribute{
		Optional: true, Computed: true,
		MarkdownDescription: "Private network to join (recommended). Changing it replaces the " + noun + ".",
		Validators:          []validator.String{uuidValidator()},
		PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown(), replaceUnlessImported()},
	}
}

// applyDataAccess sends the public access settings when they changed; cur
// fills the ones the configuration leaves unset.
func applyDataAccess(ctx context.Context, pd *providerData, diags *diag.Diagnostics, rt, id string, st *dataAccess, plan dataAccess, cur *client.DataInstance) {
	known := func(v interface {
		IsNull() bool
		IsUnknown() bool
	}) bool {
		return !v.IsNull() && !v.IsUnknown()
	}
	changed := false
	in := cur.PublicAccess
	if known(plan.PublicAccess) && (st == nil || !plan.PublicAccess.Equal(st.PublicAccess)) && plan.PublicAccess.ValueBool() != in.Enabled {
		in.Enabled, changed = plan.PublicAccess.ValueBool(), true
	}
	if known(plan.AllowAnySource) && plan.AllowAnySource.ValueBool() != in.AllowAnySource {
		in.AllowAnySource, changed = plan.AllowAnySource.ValueBool(), true
	}
	if known(plan.AllowedCIDRs) {
		var want []string
		diags.Append(plan.AllowedCIDRs.ElementsAs(ctx, &want, false)...)
		if !sameSet(want, in.Allowlist) {
			in.Allowlist, changed = want, true
		}
	}
	if !changed {
		return
	}
	if _, err := pd.client.SetDataPublicAccess(ctx, id, in); err != nil {
		addAPIError(diags, "set public access of "+id, rt, err)
	}
}

func readDataAccess(m *dataAccess, inst *client.DataInstance) {
	m.PublicAccess = types.BoolValue(inst.PublicAccess.Enabled)
	m.AllowAnySource = types.BoolValue(inst.PublicAccess.AllowAnySource)
	m.AllowedCIDRs = stringSetValue(inst.PublicAccess.Allowlist)
}

func (m *dataAccess) nullUnknowns() {
	for _, v := range []*types.Bool{&m.PublicAccess, &m.AllowAnySource} {
		if v.IsUnknown() {
			*v = types.BoolNull()
		}
	}
	if m.AllowedCIDRs.IsUnknown() {
		m.AllowedCIDRs = types.SetNull(types.StringType)
	}
}

func sameSet(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

// waitDataReady polls the instance until it is available; failed is
// permanent.
func waitDataReady(ctx context.Context, pd *providerData, id string) error {
	return pd.client.Poll(ctx, client.PollOptions{Interval: pd.pollInterval, What: "instance " + id + " to be available"},
		func(ctx context.Context) (bool, string, error) {
			inst, err := pd.client.GetDataInstance(ctx, id)
			if err != nil {
				return false, "", err
			}
			if inst.State == client.DataStateFailed {
				return false, "", &client.PermanentError{Msg: "the instance failed to start; Faastic support has been notified. Destroy and recreate it, or open a ticket"}
			}
			return inst.State == client.DataStateAvailable, inst.State, nil
		})
}

// paramValue turns a configured parameter into the JSON value the API
// expects: a number or boolean when it reads as one, else the string.
func paramValue(s string) any {
	if s == "true" || s == "false" {
		return s == "true"
	}
	if i, err := strconv.ParseInt(s, 10, 64); err == nil {
		return i
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil && !strings.ContainsAny(s, "eEnN") {
		return f
	}
	return s
}

// paramString renders a parameter the API returns.
func paramString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case bool:
		return strconv.FormatBool(t)
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case nil:
		return ""
	}
	return fmt.Sprint(v)
}
