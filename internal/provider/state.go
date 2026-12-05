// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"errors"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// stringOrNull is types.StringNull() for "", else the value.
func stringOrNull(s string) types.String {
	if s == "" {
		return types.StringNull()
	}
	return types.StringValue(s)
}

// int64Or is the value of v, or def when v is null or unknown.
func int64Or(v types.Int64, def int64) int64 {
	if v.IsNull() || v.IsUnknown() {
		return def
	}
	return v.ValueInt64()
}

// stringOr is the value of v, or def when v is null or unknown.
func stringOr(v types.String, def string) string {
	if v.IsNull() || v.IsUnknown() {
		return def
	}
	return v.ValueString()
}

// stringListValue converts a list of strings; nil is an empty list (computed
// lists are known after apply).
func stringListValue(in []string) types.List {
	elems := make([]types.String, len(in))
	for i, s := range in {
		elems[i] = types.StringValue(s)
	}
	v, _ := types.ListValueFrom(context.Background(), types.StringType, elems)
	return v
}

// stringSetValue converts a set of strings; nil is an empty set.
func stringSetValue(in []string) types.Set {
	elems := make([]types.String, len(in))
	for i, s := range in {
		elems[i] = types.StringValue(s)
	}
	v, _ := types.SetValueFrom(context.Background(), types.StringType, elems)
	return v
}

// stringMapValue converts a map of strings; nil is an empty map.
func stringMapValue(in map[string]string) types.Map {
	if in == nil {
		in = map[string]string{}
	}
	v, _ := types.MapValueFrom(context.Background(), types.StringType, in)
	return v
}

// stringsFromMap reads a known map of strings; null or unknown is nil.
func stringsFromMap(ctx context.Context, m types.Map) (map[string]string, diag.Diagnostics) {
	if m.IsNull() || m.IsUnknown() {
		return nil, nil
	}
	out := map[string]string{}
	diags := m.ElementsAs(ctx, &out, false)
	return out, diags
}

// errFromDiags flattens error diagnostics into one error.
func errFromDiags(d diag.Diagnostics) error {
	var parts []string
	for _, e := range d.Errors() {
		parts = append(parts, e.Summary()+": "+e.Detail())
	}
	return errors.New(strings.Join(parts, "; "))
}
