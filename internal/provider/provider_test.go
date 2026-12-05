// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"bytes"
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-log/tflogtest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/Faastic/terraform-provider-faastic/internal/client"
	"github.com/Faastic/terraform-provider-faastic/internal/mockapi"
)

func TestLogfMasksToken(t *testing.T) {
	token := mockapi.Token
	var buf bytes.Buffer
	ctx := tflogtest.RootLogger(context.Background(), &buf)
	newLogf(token)(ctx, "request with "+token, map[string]any{"path": "/v1/x/" + token, "status": 200})
	out := buf.String()
	if out == "" || strings.Contains(out, token) {
		t.Fatalf("log %q", out)
	}
}

func TestNormalizeEndpoint(t *testing.T) {
	ok := map[string]string{
		"https://api.faastic.com/": "https://api.faastic.com",
		"http://localhost:8080":    "http://localhost:8080",
		"http://127.0.0.1:1":       "http://127.0.0.1:1",
	}
	for in, want := range ok {
		got, msg := normalizeEndpoint(in)
		if msg != "" || got != want {
			t.Errorf("%q: got %q msg %q", in, got, msg)
		}
	}
	bad := []string{
		"api.faastic.com", "https://api.faastic.com/v1", "https://u:p@api.faastic.com", "https://api.faastic.com?x=1",
		"http://api.faastic.com", "ftp://x", mockapi.Token, "https://x/" + mockapi.Token,
	}
	for _, in := range bad {
		_, msg := normalizeEndpoint(in)
		if msg == "" {
			t.Errorf("%q accepted", in)
		}
		if strings.Contains(msg, "u:p") || strings.Contains(msg, mockapi.Token) || strings.Contains(msg, "x=1") {
			t.Errorf("%q: message leaks the value: %s", in, msg)
		}
	}
}

func TestTokenShape(t *testing.T) {
	if !tokenRe.MatchString(mockapi.Token) || tokenRe.MatchString("blt_abc") || tokenRe.MatchString("fst_") {
		t.Fatal("token regexp")
	}
}

func TestAPIErrorDiagnostics(t *testing.T) {
	cases := []struct {
		err     error
		summary string
		detail  string
	}{
		{&client.APIError{Status: 401, Message: "Invalid API token"}, "Faastic authentication failed", "FAASTIC_TOKEN"},
		{&client.APIError{Status: 403, Code: "forbidden", Message: "This API token isn't allowed to use dns",
			Details: map[string]any{"missingAreas": []any{"dns"}}}, "API token lacks an area", "faastic_dns_zone needs the area dns"},
		{&client.APIError{Status: 403, Message: "This API token is read-only"}, "Read-only API token", "read and write"},
		{&client.APIError{Status: 409, Message: "That zone is already managed here"}, "Resource already exists", "terraform import faastic_dns_zone"},
		{&client.APIError{Status: 409, Message: "No private network capacity left right now."}, "create x failed", "HTTP 409"},
		{&client.APIError{Status: 402, Code: "insufficient_credit", Message: "short by €3"}, "Insufficient credit", "Top up"},
		{context.Canceled, "Interrupted", "interrupted"},
		{&client.PollTimeoutError{What: "x"}, "Timed out", "timed out"},
	}
	for _, c := range cases {
		s, d := apiErrorDiagnostic("create x", "faastic_dns_zone", c.err)
		if s != c.summary || !strings.Contains(d, c.detail) {
			t.Errorf("%v: got %q / %q", c.err, s, d)
		}
	}
}

func TestParseImportID(t *testing.T) {
	id := "0B6C1A2E-0000-4000-8000-000000000001"
	parts, err := parseImportID("faastic_dns_record", id+"/"+id, 2)
	if err != nil || parts[0] != strings.ToLower(id) {
		t.Fatal(parts, err)
	}
	for _, bad := range []string{id, id + "/x", "a/b/c", ""} {
		if _, err := parseImportID("faastic_dns_record", bad, 2); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestResolveRecordName(t *testing.T) {
	for in, want := range map[string]string{
		"@": "example.com", "": "example.com", "www": "www.example.com", "WWW.": "www.example.com",
		"www.example.com": "www.example.com", "example.com": "example.com", "_dmarc": "_dmarc.example.com", "*": "*.example.com",
	} {
		if got := resolveRecordName("example.com", in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	if relativeRecordName("example.com", "example.com") != "@" || relativeRecordName("example.com", "a.b.example.com") != "a.b" {
		t.Fatal("relative")
	}
}

func TestProviderConfigure(t *testing.T) {
	withMock(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      `provider "faastic" { organization_id = "0b6c1a2e-0000-4000-8000-0000000000ff" }` + "\n" + `data "faastic_projects" "all" {}`,
				ExpectError: regexp.MustCompile(`Token belongs to another organization`),
			},
			{
				Config:      `provider "faastic" { token = "nope" }` + "\n" + `data "faastic_projects" "all" {}`,
				ExpectError: regexp.MustCompile(`Malformed Faastic API token`),
			},
			{
				Config:      `provider "faastic" { token = "fst_wrongtoken0123456789abcdefghijkl" }` + "\n" + `data "faastic_projects" "all" {}`,
				ExpectError: regexp.MustCompile(`Faastic authentication failed`),
			},
			{
				Config: `provider "faastic" { organization_id = "` + mockapi.OrgID + `" }` + "\n" + `data "faastic_projects" "all" {}`,
				Check:  resource.TestCheckResourceAttr("data.faastic_projects.all", "projects.0.name", "Default"),
			},
		},
	})
}
