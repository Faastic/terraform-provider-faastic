// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework-validators/datasourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Faastic/terraform-provider-faastic/internal/client"
)

// The catalog data sources read the public GET /v1/catalog of the brand the
// endpoint belongs to, once per provider process.

func init() {
	registerDataSource(func() datasource.DataSource { return &zonesDataSource{} })
	registerDataSource(func() datasource.DataSource { return &zoneDataSource{} })
	registerDataSource(func() datasource.DataSource { return &imagesDataSource{} })
	registerDataSource(func() datasource.DataSource { return &imageDataSource{} })
	registerDataSource(func() datasource.DataSource { return &productsDataSource{} })
	registerDataSource(func() datasource.DataSource { return &productDataSource{} })
}

// catalogDS is the common part of the catalog data sources.
type catalogDS struct{ pd *providerData }

func (d *catalogDS) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.pd = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *catalogDS) catalog(ctx context.Context, diags interface{ AddError(string, string) }) *client.Catalog {
	cat, err := d.pd.getCatalog(ctx)
	if err != nil {
		s, det := apiErrorDiagnostic("read the catalog", "", err)
		diags.AddError(s, det)
		return nil
	}
	return cat
}

// computedStrings builds computed string attributes with descriptions.
func computedStrings(desc map[string]string) map[string]schema.Attribute {
	out := map[string]schema.Attribute{}
	for k, v := range desc {
		out[k] = schema.StringAttribute{Computed: true, MarkdownDescription: v}
	}
	return out
}

// ---------------------------------------------------------------- zones

var zoneDescs = map[string]string{
	"id": "Zone UUID.", "slug": "Stable slug, e.g. `be-ghe-1`.", "name": "Display name.",
	"country_code": "ISO country code.", "city": "City.", "description": "Description.",
}

var zoneAttrTypes = map[string]attr.Type{
	"id": types.StringType, "slug": types.StringType, "name": types.StringType,
	"country_code": types.StringType, "city": types.StringType, "description": types.StringType,
}

func zoneValues(z client.Zone) map[string]attr.Value {
	return map[string]attr.Value{
		"id": types.StringValue(z.ID), "slug": types.StringValue(z.Slug), "name": types.StringValue(z.Name),
		"country_code": stringOrNull(z.CountryCode), "city": stringOrNull(z.City), "description": stringOrNull(z.Description),
	}
}

type zonesDataSource struct{ catalogDS }

func (d *zonesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_zones"
}

func (d *zonesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The locations (zones) servers and load balancers can be ordered in now.",
		Attributes: map[string]schema.Attribute{
			"zones": schema.ListNestedAttribute{Computed: true, MarkdownDescription: "The zones.",
				NestedObject: schema.NestedAttributeObject{Attributes: computedStrings(zoneDescs)}},
		},
	}
}

func (d *zonesDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	cat := d.catalog(ctx, &resp.Diagnostics)
	if cat == nil {
		return
	}
	elems := make([]attr.Value, len(cat.Zones))
	for i, z := range cat.Zones {
		elems[i] = types.ObjectValueMust(zoneAttrTypes, zoneValues(z))
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("zones"),
		types.ListValueMust(types.ObjectType{AttrTypes: zoneAttrTypes}, elems))...)
}

type zoneDataSource struct{ catalogDS }

func (d *zoneDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_zone"
}

func (d *zoneDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := computedStrings(zoneDescs)
	attrs["id"] = schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: zoneDescs["id"]}
	attrs["slug"] = schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: zoneDescs["slug"]}
	resp.Schema = schema.Schema{
		MarkdownDescription: "One zone that can be ordered in now, by `slug` or `id`.",
		Attributes:          attrs,
	}
}

func (d *zoneDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("slug"))}
}

func (d *zoneDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var id, slug types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("id"), &id)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("slug"), &slug)...)
	cat := d.catalog(ctx, &resp.Diagnostics)
	if cat == nil || resp.Diagnostics.HasError() {
		return
	}
	var hits []client.Zone
	for _, z := range cat.Zones {
		if (!id.IsNull() && eqID(z.ID, id.ValueString())) || (!slug.IsNull() && z.Slug == slug.ValueString()) {
			hits = append(hits, z)
		}
	}
	if !oneMatch(&resp.Diagnostics, "zone", fmt.Sprintf("%s%s", id.ValueString(), slug.ValueString()), len(hits)) {
		return
	}
	for k, v := range zoneValues(hits[0]) {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(k), v)...)
	}
}

// ---------------------------------------------------------------- images

var imageDescs = map[string]string{
	"id": "Image UUID.", "slug": "Stable slug, e.g. `ubuntu-24.04`.", "os_family": "OS family, e.g. `linux`.",
	"os_name": "OS name, e.g. `Ubuntu`.", "os_version": "OS version, e.g. `24.04`.", "label": "Display name.",
}

var imageAttrTypes = map[string]attr.Type{
	"id": types.StringType, "slug": types.StringType, "os_family": types.StringType, "os_name": types.StringType,
	"os_version": types.StringType, "label": types.StringType, "is_default": types.BoolType,
	"zone_ids": types.ListType{ElemType: types.StringType},
}

func imageAttributes() map[string]schema.Attribute {
	a := computedStrings(imageDescs)
	a["is_default"] = schema.BoolAttribute{Computed: true, MarkdownDescription: "The image the portal preselects."}
	a["zone_ids"] = schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Zones the image can be installed in."}
	return a
}

func imageValues(t client.OSTemplate) map[string]attr.Value {
	zones := append([]string(nil), t.ZoneIDs...)
	sort.Strings(zones)
	return map[string]attr.Value{
		"id": types.StringValue(t.ID), "slug": types.StringValue(t.Slug), "os_family": stringOrNull(t.OSFamily),
		"os_name": stringOrNull(t.OSName), "os_version": stringOrNull(t.OSVersion), "label": stringOrNull(t.Label),
		"is_default": types.BoolValue(t.IsDefault), "zone_ids": stringListValue(zones),
	}
}

// imageInZone reports whether the image is installable in zone (id or slug); "" matches every image.
func imageInZone(cat *client.Catalog, t client.OSTemplate, zone string) bool {
	if zone == "" {
		return true
	}
	for _, zid := range t.ZoneIDs {
		for _, z := range cat.Zones {
			if eqID(z.ID, zid) && (eqID(z.ID, zone) || z.Slug == zone) {
				return true
			}
		}
	}
	return false
}

type imagesDataSource struct{ catalogDS }

func (d *imagesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_images"
}

func (d *imagesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The OS images servers can be installed with.",
		Attributes: map[string]schema.Attribute{
			"zone": schema.StringAttribute{Optional: true, MarkdownDescription: "Only images installable in this zone (slug or id)."},
			"images": schema.ListNestedAttribute{Computed: true, MarkdownDescription: "The images.",
				NestedObject: schema.NestedAttributeObject{Attributes: imageAttributes()}},
		},
	}
}

func (d *imagesDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var zone types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("zone"), &zone)...)
	cat := d.catalog(ctx, &resp.Diagnostics)
	if cat == nil || resp.Diagnostics.HasError() {
		return
	}
	elems := []attr.Value{}
	for _, t := range cat.OSTemplates {
		if imageInZone(cat, t, zone.ValueString()) {
			elems = append(elems, types.ObjectValueMust(imageAttrTypes, imageValues(t)))
		}
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("images"),
		types.ListValueMust(types.ObjectType{AttrTypes: imageAttrTypes}, elems))...)
}

type imageDataSource struct{ catalogDS }

func (d *imageDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_image"
}

func (d *imageDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := imageAttributes()
	attrs["id"] = schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: imageDescs["id"]}
	attrs["slug"] = schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: imageDescs["slug"]}
	attrs["zone"] = schema.StringAttribute{Optional: true, MarkdownDescription: "Fail unless the image is installable in this zone (slug or id)."}
	resp.Schema = schema.Schema{MarkdownDescription: "One OS image, by `slug` or `id`.", Attributes: attrs}
}

func (d *imageDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("slug"))}
}

func (d *imageDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var id, slug, zone types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("id"), &id)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("slug"), &slug)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("zone"), &zone)...)
	cat := d.catalog(ctx, &resp.Diagnostics)
	if cat == nil || resp.Diagnostics.HasError() {
		return
	}
	var hits []client.OSTemplate
	for _, t := range cat.OSTemplates {
		if ((!id.IsNull() && eqID(t.ID, id.ValueString())) || (!slug.IsNull() && t.Slug == slug.ValueString())) &&
			imageInZone(cat, t, zone.ValueString()) {
			hits = append(hits, t)
		}
	}
	what := id.ValueString() + slug.ValueString()
	if zone.ValueString() != "" {
		what += " in zone " + zone.ValueString()
	}
	if !oneMatch(&resp.Diagnostics, "image", what, len(hits)) {
		return
	}
	for k, v := range imageValues(hits[0]) {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(k), v)...)
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("zone"), zone)...)
}

// ---------------------------------------------------------------- products

var priceAttrTypes = map[string]attr.Type{
	"period": types.StringType, "amount_cents": types.Int64Type, "setup_fee_cents": types.Int64Type, "currency": types.StringType,
}

var productAttrTypes = map[string]attr.Type{
	"id": types.StringType, "type": types.StringType, "name": types.StringType, "description": types.StringType,
	"available": types.BoolType, "prices": types.ListType{ElemType: types.ObjectType{AttrTypes: priceAttrTypes}},
}

func productAttributes() map[string]schema.Attribute {
	a := computedStrings(map[string]string{
		"id": "Product UUID.", "type": "Service type the product creates, e.g. `vps`.",
		"name": "Name.", "description": "Description.",
	})
	a["available"] = schema.BoolAttribute{Computed: true, MarkdownDescription: "In stock."}
	a["prices"] = schema.ListNestedAttribute{Computed: true, MarkdownDescription: "Prices per billing period, excluding VAT.",
		NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
			"period":          schema.StringAttribute{Computed: true, MarkdownDescription: "`monthly`, `quarterly`, `semiannual`, `annual`, …"},
			"amount_cents":    schema.Int64Attribute{Computed: true, MarkdownDescription: "Price per period in cents."},
			"setup_fee_cents": schema.Int64Attribute{Computed: true, MarkdownDescription: "One-time setup fee in cents."},
			"currency":        schema.StringAttribute{Computed: true, MarkdownDescription: "ISO currency code."},
		}}}
	return a
}

func productValues(p client.Product) map[string]attr.Value {
	prices := make([]attr.Value, len(p.Prices))
	for i, pr := range p.Prices {
		prices[i] = types.ObjectValueMust(priceAttrTypes, map[string]attr.Value{
			"period": types.StringValue(pr.Period), "amount_cents": types.Int64Value(pr.AmountCents),
			"setup_fee_cents": types.Int64Value(pr.SetupFeeCents), "currency": types.StringValue(pr.Currency),
		})
	}
	return map[string]attr.Value{
		"id": types.StringValue(p.ID), "type": types.StringValue(p.Type), "name": types.StringValue(p.Name),
		"description": stringOrNull(p.Description), "available": types.BoolValue(p.Availability.Available || p.Availability.Unlimited),
		"prices": types.ListValueMust(types.ObjectType{AttrTypes: priceAttrTypes}, prices),
	}
}

type productsDataSource struct{ catalogDS }

func (d *productsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_products"
}

func (d *productsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The products for sale under the endpoint's brand.",
		Attributes: map[string]schema.Attribute{
			"type": schema.StringAttribute{Optional: true, MarkdownDescription: "Only products of this type, e.g. `vps`."},
			"products": schema.ListNestedAttribute{Computed: true, MarkdownDescription: "The products.",
				NestedObject: schema.NestedAttributeObject{Attributes: productAttributes()}},
		},
	}
}

func (d *productsDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var typ types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("type"), &typ)...)
	cat := d.catalog(ctx, &resp.Diagnostics)
	if cat == nil || resp.Diagnostics.HasError() {
		return
	}
	elems := []attr.Value{}
	for _, p := range cat.Products {
		if typ.IsNull() || p.Type == typ.ValueString() {
			elems = append(elems, types.ObjectValueMust(productAttrTypes, productValues(p)))
		}
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("products"),
		types.ListValueMust(types.ObjectType{AttrTypes: productAttrTypes}, elems))...)
}

type productDataSource struct{ catalogDS }

func (d *productDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_product"
}

func (d *productDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := productAttributes()
	attrs["id"] = schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Product UUID."}
	attrs["name"] = schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Exact name."}
	attrs["type"] = schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "With `name`: narrow to this type."}
	resp.Schema = schema.Schema{
		MarkdownDescription: "One product, by `id` or by exact `name` (optionally with `type`). Products have no " +
			"stable slug yet; a renamed product breaks a lookup by name.",
		Attributes: attrs,
	}
}

func (d *productDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("name"))}
}

func (d *productDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var id, name, typ types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("id"), &id)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("name"), &name)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("type"), &typ)...)
	cat := d.catalog(ctx, &resp.Diagnostics)
	if cat == nil || resp.Diagnostics.HasError() {
		return
	}
	var hits []client.Product
	for _, p := range cat.Products {
		if !id.IsNull() && eqID(p.ID, id.ValueString()) ||
			!name.IsNull() && p.Name == name.ValueString() && (typ.IsNull() || p.Type == typ.ValueString()) {
			hits = append(hits, p)
		}
	}
	if !oneMatch(&resp.Diagnostics, "product", id.ValueString()+name.ValueString(), len(hits)) {
		return
	}
	for k, v := range productValues(hits[0]) {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(k), v)...)
	}
}
