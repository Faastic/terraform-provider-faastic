// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	dschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	pschema "github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	rschema "github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// snapshotPath is the schema contract: every change of a name, type or flag
// shows up in review as a diff of this file.
const snapshotPath = "testdata/schema.snapshot.json"

// TestSchemaSnapshot reduces the schema of the provider, of every resource
// and of every data source to names, types and flags, adds ImportIDForms,
// and compares the result with testdata/schema.snapshot.json byte for byte.
// UPDATE_SNAPSHOT=1 rewrites the file instead. The test skips while the file
// does not exist: it is created once every resource is registered.
func TestSchemaSnapshot(t *testing.T) {
	got, err := buildSchemaSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("UPDATE_SNAPSHOT") == "1" {
		if err := os.MkdirAll(filepath.Dir(snapshotPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(snapshotPath, got, 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %s", snapshotPath)
		return
	}
	want, err := os.ReadFile(snapshotPath)
	if errors.Is(err, fs.ErrNotExist) {
		t.Skipf("%s does not exist yet; create it with UPDATE_SNAPSHOT=1 once every resource is registered", snapshotPath)
	}
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s is out of date: the provider schema changed.\nRun: UPDATE_SNAPSHOT=1 go test ./internal/provider/ -run '^TestSchemaSnapshot$'\n"+
			"\ngot:\n%s", snapshotPath, got)
	}
}

// TestSchemaSnapshotFormat checks the reduction itself, whether or not the
// snapshot file exists yet.
func TestSchemaSnapshotFormat(t *testing.T) {
	b, err := buildSchemaSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["format"] != "faastic.provider-schema.v1" {
		t.Fatalf("format %v", doc["format"])
	}
	prov := doc["provider"].(map[string]any)
	if prov["source"] != providerSource {
		t.Fatalf("source %v", prov["source"])
	}
	token := prov["attributes"].(map[string]any)["token"].(map[string]any)
	if token["sensitive"] != true || token["optional"] != true || token["type"] != "string" || token["required"] != nil {
		t.Fatalf("token %v", token)
	}
	zones := doc["data_sources"].(map[string]any)["faastic_zones"].(map[string]any)["attributes"].(map[string]any)["zones"].(map[string]any)
	if zones["type"] != "list(object)" || zones["computed"] != true {
		t.Fatalf("zones %v", zones)
	}
	nested := zones["attributes"].(map[string]any)
	if nested["slug"].(map[string]any)["type"] != "string" {
		t.Fatalf("zones nested %v", nested)
	}
	// The import forms hold literal angle brackets; HTML escaping would write
	// them as the JSON escapes u003c / u003e (backslash-prefixed) and break the
	// byte comparison. "\x5c" is a backslash.
	if !bytes.HasSuffix(b, []byte("}\n")) || bytes.Contains(b, []byte("\x5cu003c")) || bytes.Contains(b, []byte("\x5cu003e")) {
		t.Fatal("encoding: one trailing newline, no HTML escaping")
	}
	if !bytes.Contains(b, []byte(`"<zone_uuid>/<record_uuid>"`)) {
		t.Fatal("import forms are missing from the snapshot")
	}
	// The forms of every resource come from ImportIDForms.
	for name, r := range doc["resources"].(map[string]any) {
		forms := r.(map[string]any)["import_id_forms"].([]any)
		if len(forms) != len(ImportIDForms[name]) {
			t.Errorf("%s: forms %v", name, forms)
		}
	}
}

// snapAttribute is what the three schema packages' attributes have in common.
type snapAttribute interface {
	GetType() attr.Type
	IsRequired() bool
	IsOptional() bool
	IsComputed() bool
	IsSensitive() bool
	IsWriteOnly() bool
}

func buildSchemaSnapshot(ctx context.Context) ([]byte, error) {
	p := New("test")()

	var presp provider.SchemaResponse
	p.Schema(ctx, provider.SchemaRequest{}, &presp)
	if presp.Diagnostics.HasError() {
		return nil, fmt.Errorf("provider schema: %v", presp.Diagnostics)
	}
	if len(presp.Schema.Blocks) > 0 {
		return nil, errors.New("provider schema: blocks are not part of the snapshot format")
	}
	provAttrs, err := snapProviderAttrs(presp.Schema.Attributes)
	if err != nil {
		return nil, fmt.Errorf("provider: %w", err)
	}

	resources := map[string]any{}
	for _, f := range p.Resources(ctx) {
		r := f()
		var m resource.MetadataResponse
		r.Metadata(ctx, resource.MetadataRequest{ProviderTypeName: providerTypeName}, &m)
		var s resource.SchemaResponse
		r.Schema(ctx, resource.SchemaRequest{}, &s)
		if s.Diagnostics.HasError() {
			return nil, fmt.Errorf("%s: %v", m.TypeName, s.Diagnostics)
		}
		if len(s.Schema.Blocks) > 0 {
			return nil, fmt.Errorf("%s: blocks are not part of the snapshot format; use attributes", m.TypeName)
		}
		attrs, err := snapResourceAttrs(s.Schema.Attributes)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", m.TypeName, err)
		}
		forms, ok := ImportIDForms[m.TypeName]
		if !ok {
			return nil, fmt.Errorf("%s: no entry in ImportIDForms", m.TypeName)
		}
		resources[m.TypeName] = map[string]any{"import_id_forms": forms, "attributes": attrs}
	}

	dataSources := map[string]any{}
	for _, f := range p.DataSources(ctx) {
		d := f()
		var m datasource.MetadataResponse
		d.Metadata(ctx, datasource.MetadataRequest{ProviderTypeName: providerTypeName}, &m)
		var s datasource.SchemaResponse
		d.Schema(ctx, datasource.SchemaRequest{}, &s)
		if s.Diagnostics.HasError() {
			return nil, fmt.Errorf("data %s: %v", m.TypeName, s.Diagnostics)
		}
		if len(s.Schema.Blocks) > 0 {
			return nil, fmt.Errorf("data %s: blocks are not part of the snapshot format; use attributes", m.TypeName)
		}
		attrs, err := snapDataSourceAttrs(s.Schema.Attributes)
		if err != nil {
			return nil, fmt.Errorf("data %s: %w", m.TypeName, err)
		}
		dataSources[m.TypeName] = map[string]any{"attributes": attrs}
	}

	doc := map[string]any{
		"format":       "faastic.provider-schema.v1",
		"provider":     map[string]any{"source": providerSource, "attributes": provAttrs},
		"resources":    resources,
		"data_sources": dataSources,
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false) // the import forms contain < and >
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func snapProviderAttrs(in map[string]pschema.Attribute) (map[string]any, error) {
	out := map[string]any{}
	for name, a := range in {
		var nested map[string]any
		kind := ""
		switch n := a.(type) {
		case pschema.SingleNestedAttribute:
			sub, err := snapProviderAttrs(n.Attributes)
			if err != nil {
				return nil, fmt.Errorf("%s.%w", name, err)
			}
			nested, kind = sub, "object"
		case pschema.ListNestedAttribute:
			sub, err := snapProviderAttrs(n.NestedObject.Attributes)
			if err != nil {
				return nil, fmt.Errorf("%s.%w", name, err)
			}
			nested, kind = sub, "list(object)"
		}
		e, err := snapEntry(name, a, kind, nested)
		if err != nil {
			return nil, err
		}
		out[name] = e
	}
	return out, nil
}

func snapResourceAttrs(in map[string]rschema.Attribute) (map[string]any, error) {
	out := map[string]any{}
	for name, a := range in {
		var nested map[string]any
		kind := ""
		// Nested attributes first: timeouts is a single nested attribute with
		// a custom object type.
		switch n := a.(type) {
		case rschema.SingleNestedAttribute:
			sub, err := snapResourceAttrs(n.Attributes)
			if err != nil {
				return nil, fmt.Errorf("%s.%w", name, err)
			}
			nested, kind = sub, "object"
		case rschema.ListNestedAttribute:
			sub, err := snapResourceAttrs(n.NestedObject.Attributes)
			if err != nil {
				return nil, fmt.Errorf("%s.%w", name, err)
			}
			nested, kind = sub, "list(object)"
		}
		e, err := snapEntry(name, a, kind, nested)
		if err != nil {
			return nil, err
		}
		out[name] = e
	}
	return out, nil
}

func snapDataSourceAttrs(in map[string]dschema.Attribute) (map[string]any, error) {
	out := map[string]any{}
	for name, a := range in {
		var nested map[string]any
		kind := ""
		switch n := a.(type) {
		case dschema.SingleNestedAttribute:
			sub, err := snapDataSourceAttrs(n.Attributes)
			if err != nil {
				return nil, fmt.Errorf("%s.%w", name, err)
			}
			nested, kind = sub, "object"
		case dschema.ListNestedAttribute:
			sub, err := snapDataSourceAttrs(n.NestedObject.Attributes)
			if err != nil {
				return nil, fmt.Errorf("%s.%w", name, err)
			}
			nested, kind = sub, "list(object)"
		}
		e, err := snapEntry(name, a, kind, nested)
		if err != nil {
			return nil, err
		}
		out[name] = e
	}
	return out, nil
}

// snapEntry renders one attribute. kind is "object" or "list(object)" for a
// nested attribute (then nested holds its attributes), else "".
func snapEntry(name string, a snapAttribute, kind string, nested map[string]any) (map[string]any, error) {
	e := map[string]any{}
	if kind == "" {
		t, err := snapTypeName(a.GetType())
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		kind = t
	} else {
		e["attributes"] = nested
	}
	e["type"] = kind
	for flag, on := range map[string]bool{
		"required":   a.IsRequired(),
		"optional":   a.IsOptional(),
		"computed":   a.IsComputed(),
		"sensitive":  a.IsSensitive(),
		"write_only": a.IsWriteOnly(),
	} {
		if on {
			e[flag] = true
		}
	}
	return e, nil
}

// snapTypeName names the attribute types the format knows. Anything else is
// an error: extend the format deliberately.
func snapTypeName(t attr.Type) (string, error) {
	switch {
	case t.Equal(types.StringType):
		return "string", nil
	case t.Equal(types.Int64Type):
		return "int64", nil
	case t.Equal(types.BoolType):
		return "bool", nil
	case t.Equal(types.Float64Type):
		return "float64", nil
	case t.Equal(types.ListType{ElemType: types.StringType}):
		return "list(string)", nil
	case t.Equal(types.MapType{ElemType: types.StringType}):
		return "map(string)", nil
	case t.Equal(types.SetType{ElemType: types.StringType}):
		return "set(string)", nil
	}
	return "", fmt.Errorf("type %s is not part of the snapshot format", t)
}
