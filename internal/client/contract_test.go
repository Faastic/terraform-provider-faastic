// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"encoding/json"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

var pathParam = regexp.MustCompile(`\{[^}]*\}`)

// knownUndocumented are routes the API serves but leaves out of its public
// OpenAPI document, with the platform gap that tracks it.
var knownUndocumented = map[string]string{
	"GET /v1/api-token": "platform PLAN P21: /api-token is filtered out of the public spec",
}

// TestContract checks every route the provider calls against the OpenAPI
// document of a live API: FAASTIC_CONTRACT_ENDPOINT (e.g. the test stack).
// Skipped without it. Nothing is written; only /v1/openapi.json is read.
func TestContract(t *testing.T) {
	endpoint := strings.TrimSuffix(os.Getenv("FAASTIC_CONTRACT_ENDPOINT"), "/")
	if endpoint == "" {
		t.Skip("FAASTIC_CONTRACT_ENDPOINT not set")
	}
	req, err := http.NewRequest(http.MethodGet, endpoint+"/v1/openapi.json", nil)
	if err != nil {
		t.Fatal(err)
	}
	if tok := os.Getenv("FAASTIC_TOKEN"); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1/openapi.json: %s", resp.Status)
	}
	var doc struct {
		Paths map[string]map[string]any `json:"paths"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for p, ops := range doc.Paths {
		for m := range ops {
			have[strings.ToUpper(m)+" "+pathParam.ReplaceAllString(p, "{}")] = true
		}
	}
	missing := 0
	for _, r := range Routes {
		if why, ok := knownUndocumented[r]; ok {
			t.Logf("%s is served but not in openapi.json (%s)", r, why)
			continue
		}
		if !have[r] {
			t.Errorf("the API does not document %s", r)
			missing++
		}
	}
	t.Logf("%d of %d routes documented", len(Routes)-missing, len(Routes))
}

// Every route is well formed.
func TestRoutesWellFormed(t *testing.T) {
	re := regexp.MustCompile(`^(GET|POST|PUT|PATCH|DELETE) /v1(/[a-z0-9{}._-]+)+$`)
	seen := map[string]bool{}
	for _, r := range Routes {
		if !re.MatchString(r) {
			t.Errorf("malformed route %q", r)
		}
		if seen[r] {
			t.Errorf("duplicate route %q", r)
		}
		seen[r] = true
	}
}
