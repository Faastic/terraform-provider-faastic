// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func newTestClient(t *testing.T, h http.HandlerFunc) (*Client, *[]time.Duration) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	var slept []time.Duration
	c, err := New(Config{
		Endpoint: srv.URL, Token: "fst_abc", UserAgent: "test-agent",
		Sleep: func(ctx context.Context, d time.Duration) error { slept = append(slept, d); return ctx.Err() },
	})
	if err != nil {
		t.Fatal(err)
	}
	c.SetOrganization("org-1")
	return c, &slept
}

func TestHeadersAndOrgPath(t *testing.T) {
	var gotPath, gotAuth, gotUA, gotKey string
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAuth, gotUA, gotKey = r.URL.EscapedPath(), r.Header.Get("Authorization"), r.Header.Get("User-Agent"), r.Header.Get("Idempotency-Key")
		_, _ = w.Write([]byte(`{"id":"p1","name":"x","slug":"x","isDefault":false}`))
	})
	p, err := c.CreateProject(context.Background(), "x")
	if err != nil || p.ID != "p1" {
		t.Fatalf("%v %v", p, err)
	}
	if gotPath != "/v1/orgs/org-1/projects" || gotAuth != "Bearer fst_abc" || gotUA != "test-agent" || !IsUUID(gotKey) {
		t.Fatalf("path %q auth %q ua %q key %q", gotPath, gotAuth, gotUA, gotKey)
	}
	// Dynamic segments are escaped.
	_, _ = c.GetProject(context.Background(), "a/b")
	if gotPath != "/v1/orgs/org-1/projects/a%2Fb" {
		t.Fatalf("escaped path %q", gotPath)
	}
}

func TestCatalogSendsNoToken(t *testing.T) {
	var auth string
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"products":[],"osTemplates":[],"zones":[{"id":"z","slug":"be-ghe-1"}]}`))
	})
	cat, err := c.GetCatalog(context.Background())
	if err != nil || len(cat.Zones) != 1 || auth != "" {
		t.Fatalf("cat %v err %v auth %q", cat, err, auth)
	}
}

func TestErrorEnvelope(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(403)
		_, _ = w.Write([]byte(`{"error":{"code":"forbidden","message":"This API token isn't allowed to use dns","details":{"missingAreas":["dns"]}}}`))
	})
	_, err := c.ListDNSZones(context.Background())
	ae, ok := AsAPIError(err)
	if !ok || ae.Status != 403 || ae.Code != "forbidden" || ae.Message != "This API token isn't allowed to use dns" {
		t.Fatalf("%#v", err)
	}
	if got := ae.MissingAreas(); len(got) != 1 || got[0] != "dns" {
		t.Fatalf("areas %v", got)
	}
	if !strings.Contains(err.Error(), "HTTP 403, forbidden") {
		t.Fatal(err.Error())
	}
}

func TestRetries(t *testing.T) {
	cases := []struct {
		name      string
		method    string
		status    int
		retry     string
		wantCalls int32
	}{
		{"GET 503 is retried", http.MethodGet, 503, "", 4},
		{"GET 500 is retried", http.MethodGet, 500, "", 4},
		{"DELETE 502 is retried", http.MethodDelete, 502, "", 4},
		{"POST 503 is not retried", http.MethodPost, 503, "", 1},
		{"PATCH 504 is not retried", http.MethodPatch, 504, "", 1},
		{"POST 429 is retried", http.MethodPost, 429, "1", 4},
		{"429 with a long Retry-After is returned", http.MethodGet, 429, "120", 1},
		{"404 is not retried", http.MethodGet, 404, "", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			c, slept := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				if tc.retry != "" {
					w.Header().Set("Retry-After", tc.retry)
				}
				w.WriteHeader(tc.status)
			})
			err := c.Do(context.Background(), tc.method, "/v1/x", nil, map[string]string{}, nil)
			if StatusOf(err) != tc.status {
				t.Fatalf("err %v", err)
			}
			if calls.Load() != tc.wantCalls {
				t.Fatalf("calls %d, want %d", calls.Load(), tc.wantCalls)
			}
			if tc.retry == "1" && (*slept)[0] != time.Second {
				t.Fatalf("Retry-After not honoured: %v", *slept)
			}
		})
	}
}

func TestRetrySucceedsAndKeepsKey(t *testing.T) {
	var calls atomic.Int32
	var keys []string
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		keys = append(keys, r.Header.Get("Idempotency-Key"))
		if calls.Add(1) == 1 {
			w.WriteHeader(429)
			return
		}
		_, _ = w.Write([]byte(`{"id":"n1"}`))
	})
	n, err := c.CreateNetwork(context.Background(), "a", "10.0.0.0/24")
	if err != nil || n.ID != "n1" {
		t.Fatal(err)
	}
	if len(keys) != 2 || keys[0] != keys[1] || keys[0] == "" {
		t.Fatalf("keys %v", keys)
	}
}

func TestMaxAttempts(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(503)
	}))
	defer srv.Close()
	c, _ := New(Config{Endpoint: srv.URL, MaxAttempts: 1, Sleep: func(context.Context, time.Duration) error { return nil }})
	_ = c.Do(context.Background(), http.MethodGet, "/v1/x", nil, nil, nil)
	if calls.Load() != 1 {
		t.Fatalf("calls %d", calls.Load())
	}
}

func TestRedirectIsNotFollowed(t *testing.T) {
	var calls atomic.Int32
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Redirect(w, r, "https://elsewhere.example/v1/x?token=secret", http.StatusFound)
	})
	err := c.Do(context.Background(), http.MethodGet, "/v1/x", nil, nil, nil)
	ae, ok := AsAPIError(err)
	if !ok || ae.Status != 302 || calls.Load() != 1 {
		t.Fatalf("%v", err)
	}
	if strings.Contains(err.Error(), "secret") || !strings.Contains(err.Error(), "elsewhere.example") {
		t.Fatalf("message %q", err.Error())
	}
}

func TestNonJSONError(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(418)
		_, _ = w.Write([]byte("<html>teapot</html>"))
	})
	err := c.Do(context.Background(), http.MethodGet, "/v1/x", nil, nil, nil)
	ae, _ := AsAPIError(err)
	if ae == nil || ae.Message != "I'm a teapot" {
		t.Fatalf("%v", err)
	}
}

func TestSingleReadsReturnNotFound(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(404)
		_, _ = w.Write([]byte(`{"error":{"code":"not_found","message":"Not found"}}`))
	})
	ctx := context.Background()
	if _, err := c.GetNetwork(ctx, "n"); !IsNotFound(err) {
		t.Fatal(err)
	}
	if _, err := c.GetFirewall(ctx, "f"); !IsNotFound(err) {
		t.Fatal(err)
	}
	if _, err := c.GetDomainContact(ctx, "c"); !IsNotFound(err) {
		t.Fatal(err)
	}
}

func TestPoll(t *testing.T) {
	c, _ := newTestClient(t, func(http.ResponseWriter, *http.Request) {})
	n := 0
	err := c.Poll(context.Background(), PollOptions{What: "x"}, func(context.Context) (bool, string, error) {
		n++
		if n == 1 {
			return false, "", &APIError{Status: 503}
		}
		return n == 3, "pending", nil
	})
	if err != nil || n != 3 {
		t.Fatalf("n %d err %v", n, err)
	}
	err = c.Poll(context.Background(), PollOptions{What: "x"}, func(context.Context) (bool, string, error) {
		return false, "", &APIError{Status: 400, Message: "bad"}
	})
	if StatusOf(err) != 400 {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	time.Sleep(2 * time.Millisecond)
	err = c.Poll(ctx, PollOptions{What: "service s"}, func(context.Context) (bool, string, error) { return false, "pending", nil })
	var pt *PollTimeoutError
	if !errors.As(err, &pt) || !strings.Contains(err.Error(), "last status pending") {
		t.Fatalf("%v", err)
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	if d := parseRetryAfter("7", now); d != 7*time.Second {
		t.Fatal(d)
	}
	if d := parseRetryAfter(now.Add(10*time.Second).Format(http.TimeFormat), now); d != 10*time.Second {
		t.Fatal(d)
	}
	if parseRetryAfter("soon", now) != 0 || parseRetryAfter("-3", now) != 0 {
		t.Fatal("bad values")
	}
}

func TestNewValidatesEndpoint(t *testing.T) {
	for _, ep := range []string{"", "ftp://x", "not a url", "https://"} {
		if _, err := New(Config{Endpoint: ep}); err == nil {
			t.Errorf("%q accepted", ep)
		}
	}
}
