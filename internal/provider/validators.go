// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"net"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
)

// uuidValidator requires a canonical UUID.
func uuidValidator() validator.String {
	return stringvalidator.RegexMatches(
		regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`),
		"must be a UUID")
}

// noSurroundingSpace refuses leading or trailing whitespace: the API trims
// it, and the stored value would differ from the configuration forever.
func noSurroundingSpace() validator.String {
	return stringvalidator.RegexMatches(regexp.MustCompile(`^(\S(.*\S)?)?$`),
		"must not start or end with whitespace (the API trims it)")
}

// zoneNameRe is a lower-case zone apex without a trailing dot, as the API stores it.
var zoneNameRe = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9-]{2,63}$`)

// resolveRecordName is the API's record name resolution: "@" or "" is the
// apex; a name that is not the apex and does not end in ".<zone>" gets the
// zone appended. Lower case, without a trailing dot.
func resolveRecordName(zone, name string) string {
	n := strings.TrimRight(strings.ToLower(strings.TrimSpace(name)), ".")
	if n == "@" || n == "" {
		return zone
	}
	if n == zone || strings.HasSuffix(n, "."+zone) {
		return n
	}
	return n + "." + zone
}

// ipValidator requires an IPv4 or IPv6 address (no CIDR).
func ipValidator() validator.String { return ipAddrValidator{} }

type ipAddrValidator struct{}

func (ipAddrValidator) Description(context.Context) string { return "must be an IPv4 or IPv6 address" }

func (v ipAddrValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (v ipAddrValidator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if net.ParseIP(req.ConfigValue.ValueString()) == nil {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid IP address",
			"\""+req.ConfigValue.ValueString()+"\" "+v.Description(ctx)+".")
	}
}
