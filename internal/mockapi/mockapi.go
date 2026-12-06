// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

// Package mockapi is an in-memory stand-in for the routes of the Faastic
// public API that the provider uses. Unit tests and the examples run
// against it. It mirrors the platform's behaviour where the provider depends
// on it (normalisation, idempotent record create, refusals), not more.
package mockapi

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"time"
)

// Token is the API token the mock accepts.
const Token = "fst_testtoken0123456789abcdefghijklmnopqrstu"

// OrgID is the organization the token belongs to.
const OrgID = "0b6c1a2e-0000-4000-8000-000000000001"

// Fixed catalog and service ids the examples refer to.
const (
	DefaultProjectID = "0b6c1a2e-0000-4000-8000-0000000000aa"
	ZoneID           = "0b6c1a2e-0000-4000-8000-0000000000b1"
	ImageID          = "0b6c1a2e-0000-4000-8000-0000000000c1"
	ProductID        = "0b6c1a2e-0000-4000-8000-0000000000d1"
	// ProductVPS4ID is a bigger VPS plan, for plan changes.
	ProductVPS4ID   = "0b6c1a2e-0000-4000-8000-0000000000d9"
	ServerID        = "0b6c1a2e-0000-4000-8000-0000000000e1"
	Server2ID       = "0b6c1a2e-0000-4000-8000-0000000000e2"
	DomainServiceID = "0b6c1a2e-0000-4000-8000-0000000000f1"
	DomainName      = "example.com"
	LoadBalancerID  = "0b6c1a2e-0000-4000-8000-0000000000a7"
)

// Server is the mock API.
type Server struct {
	*httptest.Server

	mu       sync.Mutex
	projects map[string]map[string]any
	services []map[string]any
	zones    map[string]map[string]any
	records  map[string][]map[string]any // by zone id
	networks map[string]map[string]any
	fws      map[string]map[string]any
	contacts map[string]map[string]any
	lbs      map[string]*lbState
	data     map[string]*dataInst
	k8s      map[string]*k8sCluster
	hosting  map[string]*hostingAcct
	certs    map[string]map[string]any
	// Requests counts requests by "METHOD path-template".
	Requests map[string]int
	// bodies keeps the last request body by "METHOD path-template".
	bodies map[string]map[string]any
	// NoDeleteRoute answers DELETE /services/{id} with 404 "Route not
	// found", as an API before platform PR #131.
	NoDeleteRoute bool
	// Fail makes the next request matching "METHOD /v1/..." fail with the status.
	Fail map[string]int
	// LoseResponse runs the next request matching "METHOD /v1/..." and then
	// answers 504, as a proxy timing out after the API did the work.
	LoseResponse map[string]bool
	billing      billingState
}

// New starts a mock API.
func New() *Server {
	s := &Server{
		projects: map[string]map[string]any{
			DefaultProjectID: {"id": DefaultProjectID, "slug": "default", "name": "Default", "isDefault": true},
		},
		services: []map[string]any{
			svc(ServerID, "vps", "web-1.example.com", map[string]string{"role": "web"}),
			svc(Server2ID, "vps", "web-2.example.com", map[string]string{"role": "web"}),
			svc(DomainServiceID, "domain", DomainName, nil),
			withProduct(svc(LoadBalancerID, "load_balancer", "lb-1", nil), ProductLBID, "LB S1"),
		},
		zones:        map[string]map[string]any{},
		records:      map[string][]map[string]any{},
		networks:     map[string]map[string]any{},
		fws:          map[string]map[string]any{},
		contacts:     map[string]map[string]any{},
		lbs:          map[string]*lbState{LoadBalancerID: {algorithm: "round_robin", ipv4: "203.0.113.10"}},
		certs:        map[string]map[string]any{},
		data:         map[string]*dataInst{},
		k8s:          map[string]*k8sCluster{},
		hosting:      map[string]*hostingAcct{},
		billing:      newBillingState(),
		LoseResponse: map[string]bool{},
		Requests:     map[string]int{},
		Fail:         map[string]int{},
	}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	return s
}

func svc(id, typ, label string, labels map[string]string) map[string]any {
	if labels == nil {
		labels = map[string]string{}
	}
	return map[string]any{
		"id": id, "type": typ, "status": "active", "productId": ProductID, "providerRef": nil, "label": label,
		"productName": "VPS S2", "endingAt": nil, "rebootRequired": false,
		"project":     map[string]any{"id": DefaultProjectID, "slug": "default", "name": "Default"},
		"nextDueDate": "2027-01-01T00:00:00.000Z", "paidThrough": "2027-01-01T00:00:00.000Z", "renewalOpen": false,
		"protection": map[string]any{"delete": false, "rebuild": false}, "labels": labels,
		"createdAt": "2026-11-01T10:00:00.000Z",
	}
}

// serviceView is a service as the API shows it (platform PR #136): `name` is
// its own name, `label` is "Plan · name" except for domains and hosting.
func serviceView(sv map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range sv {
		out[k] = v
	}
	out["name"] = sv["label"]
	if t := str(sv, "type"); t != "domain" && t != "shared_hosting" && str(sv, "productName") != "" {
		out["label"] = str(sv, "productName") + " · " + str(sv, "label")
	}
	return out
}

func newID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

type apiErr struct {
	status  int
	code    string
	msg     string
	details map[string]any
}

func errNotFound(msg string) *apiErr { return &apiErr{status: 404, code: "not_found", msg: msg} }
func errInvalid(msg string) *apiErr  { return &apiErr{status: 400, code: "validation_error", msg: msg} }
func errConflict(msg string) *apiErr { return &apiErr{status: 409, code: "conflict", msg: msg} }

// errConflictReason is the platform's ConflictError with details.reason.
func errConflictReason(reason, msg string) *apiErr {
	return &apiErr{status: 409, code: "conflict", msg: msg, details: map[string]any{"reason": reason}}
}
func write(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := r.Method + " " + r.URL.Path
	if st, ok := s.Fail[key]; ok {
		delete(s.Fail, key)
		write(w, st, map[string]any{"error": map[string]any{"code": "unavailable", "message": "injected failure"}})
		return
	}
	if r.URL.Path != "/v1/catalog" && r.Header.Get("Authorization") != "Bearer "+Token {
		write(w, 401, map[string]any{"error": map[string]any{"code": "unauthorized", "message": "Invalid API token"}})
		return
	}
	var body map[string]any
	if r.Body != nil && (r.Method == http.MethodPost || r.Method == http.MethodPatch || r.Method == http.MethodPut) {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	if body == nil {
		body = map[string]any{}
	}
	idemKey := r.Header.Get("Idempotency-Key")
	ordering := r.Method == http.MethodPost && (strings.HasSuffix(r.URL.Path, "/orders") || strings.HasSuffix(r.URL.Path, "/domains/order") ||
		strings.HasSuffix(r.URL.Path, "/cart/checkout") || strings.HasSuffix(r.URL.Path, "/hosting/order"))
	if ordering && idemKey != "" {
		if prev, ok := s.billing.idem[idemKey]; ok {
			if prev.hash != hashBody(r.URL.Path, body) {
				write(w, 422, map[string]any{"error": map[string]any{"code": "idempotency_key_reused", "message": "This Idempotency-Key was already used for a different request"}})
				return
			}
			s.Requests["replayed"]++
			w.Header().Set("Idempotent-Replayed", "true")
			write(w, prev.status, prev.body)
			return
		}
	}
	status, out, e := s.route(r.Method, strings.TrimPrefix(r.URL.Path, "/v1"), body)
	if ordering && idemKey != "" && e == nil {
		s.billing.idem[idemKey] = idemEntry{hash: hashBody(r.URL.Path, body), status: status, body: out}
	}
	if s.LoseResponse[key] {
		delete(s.LoseResponse, key)
		write(w, 504, map[string]any{"error": map[string]any{"code": "gateway_timeout", "message": "Gateway Timeout"}})
		return
	}
	if e != nil {
		errBody := map[string]any{"code": e.code, "message": e.msg}
		if e.details != nil {
			errBody["details"] = e.details
		}
		write(w, e.status, map[string]any{"error": errBody})
		return
	}
	write(w, status, out)
}

func str(m map[string]any, k string) string {
	v, _ := m[k].(string)
	return v
}

// route dispatches one request; parts are the path segments after /orgs/<org>.
func (s *Server) route(method, p string, body map[string]any) (int, any, *apiErr) {
	if p == "/api-token" && method == http.MethodGet {
		s.Requests["GET /api-token"]++
		return 200, map[string]any{"organizationId": OrgID, "organizationName": "Acme", "name": "terraform",
			"scope": "read_write", "expiresAt": nil, "areas": nil, "projectIds": nil, "serviceIds": nil, "allowedIps": nil}, nil
	}
	if p == "/catalog" && method == http.MethodGet {
		s.Requests["GET /catalog"]++
		return 200, catalog(), nil
	}
	prefix := "/orgs/" + OrgID
	if !strings.HasPrefix(p, prefix+"/") {
		return 0, nil, errNotFound("Route not found")
	}
	seg := strings.Split(strings.TrimPrefix(p, prefix+"/"), "/")
	tmpl := method + " " + templateOf(seg)
	s.Requests[tmpl]++
	if s.bodies == nil {
		s.bodies = map[string]map[string]any{}
	}
	s.bodies[tmpl] = body
	switch tmpl {
	// projects
	case "GET projects":
		return 200, sortedValues(s.projects, "name"), nil
	case "POST projects":
		name := strings.TrimSpace(str(body, "name"))
		if name == "" {
			return 0, nil, errInvalid("body/name must NOT have fewer than 1 characters")
		}
		id := newID()
		s.projects[id] = map[string]any{"id": id, "slug": strings.ToLower(strings.ReplaceAll(name, " ", "-")), "name": name, "isDefault": false}
		return 201, s.projects[id], nil
	case "GET projects/:id":
		if pr := s.projects[seg[1]]; pr != nil {
			return 200, pr, nil
		}
		return 0, nil, errNotFound("Project not found")
	case "PATCH projects/:id":
		pr := s.projects[seg[1]]
		if pr == nil {
			return 0, nil, errNotFound("Project not found")
		}
		pr["name"] = strings.TrimSpace(str(body, "name"))
		return 200, pr, nil
	case "DELETE projects/:id":
		pr := s.projects[seg[1]]
		if pr == nil {
			return 0, nil, errNotFound("Project not found")
		}
		if pr["isDefault"] == true {
			return 0, nil, errConflict("The Default project cannot be deleted")
		}
		delete(s.projects, seg[1])
		return 200, map[string]any{"ok": true}, nil

	// services
	case "GET services":
		live := []map[string]any{}
		for _, sv := range s.services {
			if sv["status"] != "terminated" {
				live = append(live, serviceView(sv))
			}
		}
		return 200, live, nil
	case "GET services/:id":
		for _, sv := range s.services {
			if sv["id"] == seg[1] {
				// A termination completes on the first read after the DELETE.
				if sv["status"] == "terminating" {
					if n := s.billing.terminatingPolls[seg[1]]; n > 0 {
						s.billing.terminatingPolls[seg[1]] = n - 1
					} else {
						sv["status"] = "terminated"
					}
				}
				out := serviceView(sv)
				out["productSlug"], out["billingMode"] = nil, nil
				for _, p := range catalog()["products"].([]any) {
					if pm := p.(map[string]any); pm["id"] == out["productId"] && pm["slug"] != nil {
						out["productSlug"] = pm["slug"]
					}
				}
				if sb := s.subOf(seg[1]); sb != nil {
					out["billingMode"] = sb["billingMode"]
				}
				return 200, out, nil
			}
		}
		return 0, nil, errNotFound("Service not found")

	// DNS
	case "GET dns/zones":
		return 200, map[string]any{"configured": true, "zones": sortedValues(s.zones, "name")}, nil
	case "POST dns/zones":
		return s.createZone(body)
	case "GET dns/zones/:id":
		z := s.zones[seg[2]]
		if z == nil {
			return 0, nil, errNotFound("Zone not found")
		}
		recs := s.records[seg[2]]
		if recs == nil {
			recs = []map[string]any{}
		}
		return 200, map[string]any{"zone": z, "records": recs, "delegatedToUs": true, "domainServiceId": z["serviceId"]}, nil
	case "DELETE dns/zones/:id":
		if s.zones[seg[2]] == nil {
			return 0, nil, errNotFound("Zone not found")
		}
		delete(s.zones, seg[2])
		delete(s.records, seg[2])
		return 200, map[string]any{"ok": true}, nil
	case "POST dns/zones/:id/dnssec":
		z := s.zones[seg[2]]
		if z == nil {
			return 0, nil, errNotFound("Zone not found")
		}
		z["dnssec"] = body["enabled"] == true
		return 200, map[string]any{"state": "signing", "enabled": z["dnssec"]}, nil
	case "POST dns/zones/:id/records":
		return s.addRecord(seg[2], body)
	case "PATCH dns/zones/:id/records/:id":
		for _, rec := range s.records[seg[2]] {
			if rec["id"] == seg[4] {
				if c, ok := body["content"].(string); ok {
					rec["content"] = strings.TrimSpace(c)
				}
				if t, ok := body["ttl"].(float64); ok {
					rec["ttl"] = t
				}
				if pr, ok := body["priority"].(float64); ok {
					rec["priority"] = pr
				}
				return 200, rec, nil
			}
		}
		return 0, nil, errNotFound("Record not found")
	case "DELETE dns/zones/:id/records/:id":
		recs := s.records[seg[2]]
		for i, rec := range recs {
			if rec["id"] == seg[4] {
				s.records[seg[2]] = append(recs[:i:i], recs[i+1:]...)
			}
		}
		return 200, map[string]any{"ok": true}, nil

	// networks
	case "GET networks":
		return 200, sortedValues(s.networks, "name"), nil
	case "POST networks":
		name, cidr := strings.TrimSpace(str(body, "name")), str(body, "cidr")
		if name == "" || len(name) > 60 {
			return 0, nil, errInvalid("Give the network a name (max 60 characters)")
		}
		if !strings.HasPrefix(cidr, "10.") && !strings.HasPrefix(cidr, "192.168.") && !strings.HasPrefix(cidr, "172.") {
			return 0, nil, errInvalid("Use a private range: 10.0.0.0/8, 172.16.0.0/12 or 192.168.0.0/16")
		}
		id := newID()
		s.networks[id] = map[string]any{"id": id, "name": name, "cidr": cidr, "vlanTag": 100 + len(s.networks),
			"createdAt": time.Now().UTC().Format(time.RFC3339), "members": []any{}}
		return 201, s.networks[id], nil
	case "GET networks/:id":
		if n := s.networks[seg[1]]; n != nil {
			return 200, n, nil
		}
		return 0, nil, errNotFound("Network not found")
	case "PATCH networks/:id":
		n := s.networks[seg[1]]
		if n == nil {
			return 0, nil, errNotFound("Network not found")
		}
		name := strings.TrimSpace(str(body, "name"))
		if name == "" || len(name) > 60 {
			return 0, nil, errInvalid("Give the network a name (max 60 characters)")
		}
		n["name"] = name
		return 200, n, nil
	case "DELETE networks/:id":
		n := s.networks[seg[1]]
		if n == nil {
			return 0, nil, errNotFound("Network not found")
		}
		if len(n["members"].([]any)) > 0 {
			return 0, nil, errInvalid("Detach every server from this network first")
		}
		delete(s.networks, seg[1])
		return 200, map[string]any{"ok": true}, nil
	case "POST networks/:id/attach":
		n := s.networks[seg[1]]
		if n == nil {
			return 0, nil, errNotFound("Network not found")
		}
		sid := str(body, "serviceId")
		if !s.isType(sid, "vps") {
			return 0, nil, errNotFound("Server not found")
		}
		members := n["members"].([]any)
		for _, m := range members {
			if m.(map[string]any)["serviceId"] == sid {
				return 200, m, nil
			}
		}
		ip := strings.SplitN(str(n, "cidr"), "/", 2)[0]
		m := map[string]any{"serviceId": sid, "nic": "net1", "address": fmt.Sprintf("%s%d", ip[:strings.LastIndex(ip, ".")+1], 10+len(members))}
		n["members"] = append(members, m)
		return 200, m, nil
	case "POST networks/:id/detach":
		n := s.networks[seg[1]]
		if n == nil {
			return 0, nil, errNotFound("Network not found")
		}
		var kept []any
		for _, m := range n["members"].([]any) {
			if m.(map[string]any)["serviceId"] != str(body, "serviceId") {
				kept = append(kept, m)
			}
		}
		if kept == nil {
			kept = []any{}
		}
		n["members"] = kept
		return 200, map[string]any{"ok": true}, nil

	// firewalls
	case "GET firewalls":
		return 200, sortedValues(s.fws, "name"), nil
	case "POST firewalls":
		name := strings.TrimSpace(str(body, "name"))
		if name == "" || len(name) > 60 {
			return 0, nil, errInvalid("Give the firewall a name (max 60 characters)")
		}
		id := newID()
		s.fws[id] = map[string]any{"id": id, "name": name, "rules": cleanRules(body["rules"]), "servers": []any{},
			"createdAt": "2026-12-05T10:00:00.000Z", "updatedAt": "2026-12-05T10:00:00.000Z"}
		return 201, s.fws[id], nil
	case "GET firewalls/:id":
		if f := s.fws[seg[1]]; f != nil {
			return 200, f, nil
		}
		return 0, nil, errNotFound("Firewall not found")
	case "PUT firewalls/:id":
		f := s.fws[seg[1]]
		if f == nil {
			return 0, nil, errNotFound("Firewall not found")
		}
		if n, ok := body["name"].(string); ok {
			f["name"] = strings.TrimSpace(n)
		}
		if _, ok := body["rules"]; ok {
			f["rules"] = cleanRules(body["rules"])
		}
		return 200, f, nil
	case "DELETE firewalls/:id":
		if s.fws[seg[1]] == nil {
			return 0, nil, errNotFound("Firewall not found")
		}
		delete(s.fws, seg[1])
		return 200, map[string]any{"ok": true}, nil
	case "POST firewalls/:id/apply", "POST firewalls/:id/remove":
		f := s.fws[seg[1]]
		if f == nil {
			return 0, nil, errNotFound("Firewall not found")
		}
		ids, _ := body["serviceIds"].([]any)
		for _, raw := range ids {
			sid, _ := raw.(string)
			if !s.isType(sid, "vps") {
				return 0, nil, errNotFound("One or more servers weren't found in this organization")
			}
		}
		servers := f["servers"].([]any)
		for _, raw := range ids {
			sid := raw.(string)
			idx := -1
			for i, sv := range servers {
				if sv.(map[string]any)["serviceId"] == sid {
					idx = i
				}
			}
			switch {
			case seg[2] == "apply" && idx < 0:
				servers = append(servers, map[string]any{"serviceId": sid, "lastSyncedAt": "2026-12-05T10:00:00.000Z", "lastError": nil})
			case seg[2] == "remove" && idx >= 0:
				servers = append(servers[:idx:idx], servers[idx+1:]...)
			}
		}
		f["servers"] = servers
		return 200, f, nil

	// domain contacts
	case "GET domain-contacts":
		return 200, sortedValues(s.contacts, "lastName"), nil
	case "POST domain-contacts":
		for _, k := range []string{"firstName", "lastName", "email", "phone", "street", "zipcode", "city", "country"} {
			if strings.TrimSpace(str(body, k)) == "" {
				return 0, nil, errInvalid("body must have required property '" + k + "'")
			}
		}
		id := newID()
		c := map[string]any{"id": id, "createdAt": "2026-12-05T10:00:00.000Z"}
		for _, k := range []string{"label", "firstName", "lastName", "email", "phone", "companyName", "street", "number", "zipcode", "city", "country"} {
			v := strings.TrimSpace(str(body, k))
			if v == "" {
				c[k] = nil
			} else {
				c[k] = v
			}
		}
		c["country"] = strings.ToUpper(str(c, "country"))
		s.contacts[id] = c
		return 201, c, nil
	case "GET domain-contacts/:id":
		if c := s.contacts[seg[1]]; c != nil {
			return 200, c, nil
		}
		return 0, nil, errNotFound("Contact not found")
	case "DELETE domain-contacts/:id":
		if s.contacts[seg[1]] == nil {
			return 0, nil, errNotFound("Contact not found")
		}
		delete(s.contacts, seg[1])
		return 200, map[string]any{"ok": true}, nil
	}
	if st, out, e, ok := s.routeBilling(tmpl, seg, body); ok {
		return st, out, e
	}
	if st, out, e, ok := s.routeData(tmpl, seg, body); ok {
		return st, out, e
	}
	if st, out, e, ok := s.routeLB(tmpl, seg, body); ok {
		return st, out, e
	}
	if st, out, e, ok := s.routeK8s(tmpl, seg, body); ok {
		return st, out, e
	}
	if st, out, e, ok := s.routeHosting(tmpl, seg, body); ok {
		return st, out, e
	}
	return 0, nil, errNotFound("Route not found")
}

func (s *Server) isType(id, typ string) bool {
	for _, sv := range s.services {
		if sv["id"] == id && sv["type"] == typ {
			return true
		}
	}
	return false
}

func (s *Server) createZone(body map[string]any) (int, any, *apiErr) {
	name := strings.TrimRight(strings.ToLower(strings.TrimSpace(str(body, "name"))), ".")
	if name != DomainName {
		return 0, nil, errInvalid("Add a DNS zone only for a domain registered with us")
	}
	for _, z := range s.zones {
		if z["name"] == name {
			return 0, nil, errConflict("That zone is already managed here")
		}
	}
	project := str(body, "projectId")
	if project == "" {
		project = DefaultProjectID
	}
	if s.projects[project] == nil {
		return 0, nil, errNotFound("Project not found")
	}
	id := newID()
	s.zones[id] = map[string]any{"id": id, "name": name, "provider": "powerdns", "providerRef": name + ".",
		"projectId": project, "serviceId": DomainServiceID, "dnssec": body["dnssec"] == true, "serial": 1,
		"createdAt": "2026-12-05T10:00:00.000Z"}
	out := map[string]any{"nameserversPointed": body["pointNameservers"] == true, "nameserverError": nil}
	for k, v := range s.zones[id] {
		out[k] = v
	}
	return 201, out, nil
}

func (s *Server) addRecord(zoneID string, body map[string]any) (int, any, *apiErr) {
	z := s.zones[zoneID]
	if z == nil {
		return 0, nil, errNotFound("Zone not found")
	}
	zone := str(z, "name")
	typ := strings.ToUpper(str(body, "type"))
	n := strings.TrimRight(strings.ToLower(strings.TrimSpace(str(body, "name"))), ".")
	switch {
	case n == "@" || n == "":
		n = zone
	case n == zone || strings.HasSuffix(n, "."+zone):
	default:
		n = n + "." + zone
	}
	content := strings.TrimSpace(str(body, "content"))
	if content == "" {
		return 0, nil, errInvalid("Record content is required")
	}
	if typ == "A" && strings.Count(content, ".") != 3 {
		return 0, nil, errInvalid("An A record needs an IPv4 address")
	}
	for _, rec := range s.records[zoneID] {
		if rec["name"] == n && rec["type"] == typ && rec["content"] == content {
			return 201, rec, nil // idempotent on exact (name, type, content)
		}
	}
	ttl := 3600.0
	if t, ok := body["ttl"].(float64); ok {
		ttl = t
	}
	rec := map[string]any{"id": newID(), "zoneId": zoneID, "name": n, "type": typ, "content": content,
		"ttl": ttl, "priority": body["priority"], "disabled": false}
	s.records[zoneID] = append(s.records[zoneID], rec)
	return 201, rec, nil
}

func cleanRules(raw any) []any {
	list, _ := raw.([]any)
	out := []any{}
	for _, r := range list {
		m := r.(map[string]any)
		c := map[string]any{"action": m["action"]}
		for _, k := range []string{"proto", "dport", "source", "comment"} {
			if v := strings.TrimSpace(str(m, k)); v != "" {
				if k == "proto" {
					v = strings.ToLower(v)
				}
				c[k] = v
			}
		}
		out = append(out, c)
	}
	return out
}

// templateOf turns path segments into a template: ids become ":id".
func templateOf(seg []string) string {
	out := make([]string, len(seg))
	for i, s := range seg {
		if len(s) == 36 && strings.Count(s, "-") == 4 {
			out[i] = ":id"
		} else {
			out[i] = s
		}
	}
	return strings.Join(out, "/")
}

func sortedValues(m map[string]map[string]any, by string) []map[string]any {
	out := make([]map[string]any, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := fmt.Sprint(out[i][by]), fmt.Sprint(out[j][by])
		if a == b {
			return fmt.Sprint(out[i]["id"]) < fmt.Sprint(out[j]["id"])
		}
		return a < b
	})
	return out
}

func catalog() map[string]any {
	return map[string]any{
		"categories": []any{},
		"products": []any{
			map[string]any{"id": ProductID, "slug": "vps-s2", "type": "vps", "name": "VPS S2", "description": "2 vCPU, 4 GB",
				"availability": map[string]any{"available": true, "remaining": nil, "unlimited": true},
				"prices":       []any{map[string]any{"period": "monthly", "amountCents": 1500, "setupFeeCents": 0, "currency": "EUR"}}},
			map[string]any{"id": ProductVPS4ID, "slug": "vps-s4", "type": "vps", "name": "VPS S4", "description": "4 vCPU, 8 GB",
				"availability": map[string]any{"available": true, "remaining": nil, "unlimited": true},
				"prices":       []any{map[string]any{"period": "monthly", "amountCents": 3000, "setupFeeCents": 0, "currency": "EUR"}}},
			map[string]any{"id": ProductPostgresID, "slug": "pg-s1", "type": "database", "name": "PostgreSQL S1", "spec": map[string]any{"engine": "postgres"},
				"availability": map[string]any{"available": true, "unlimited": true},
				"prices":       []any{map[string]any{"period": "monthly", "amountCents": 2500, "setupFeeCents": 0, "currency": "EUR"}}},
			map[string]any{"id": ProductValkeyID, "slug": "valkey-s1", "type": "database", "name": "Valkey S1", "spec": map[string]any{"engine": "valkey"},
				"availability": map[string]any{"available": true, "unlimited": true},
				"prices":       []any{map[string]any{"period": "monthly", "amountCents": 1200, "setupFeeCents": 0, "currency": "EUR"}}},
			map[string]any{"id": ProductS3ID, "slug": "s3-250", "type": "object_storage", "name": "S3 250 GB", "spec": map[string]any{"engine": "garage"},
				"availability": map[string]any{"available": true, "unlimited": true},
				"prices":       []any{map[string]any{"period": "monthly", "amountCents": 900, "setupFeeCents": 0, "currency": "EUR"}}},
			map[string]any{"id": ProductLBID, "slug": "lb-s1", "type": "load_balancer", "name": "LB S1",
				"availability": map[string]any{"available": true, "unlimited": true},
				"prices":       []any{map[string]any{"period": "monthly", "amountCents": 1000, "setupFeeCents": 0, "currency": "EUR"}}},
			k8sProduct(),
			hostingProduct(),
			map[string]any{"id": "0b6c1a2e-0000-4000-8000-0000000000d2", "type": "domain", "name": ".be domain",
				"availability": map[string]any{"available": true, "unlimited": true},
				"prices":       []any{map[string]any{"period": "annual", "amountCents": 900, "setupFeeCents": 0, "currency": "EUR"}}},
		},
		"osTemplates": []any{
			map[string]any{"id": ImageID, "slug": "ubuntu-24.04", "osFamily": "linux", "osName": "Ubuntu", "osVersion": "24.04",
				"label": "Ubuntu 24.04 LTS", "isDefault": true, "sortOrder": 1, "zoneIds": []any{ZoneID}},
		},
		"zones": []any{
			map[string]any{"id": ZoneID, "slug": "be-ghe-1", "name": "Ghent 1", "countryCode": "BE", "city": "Ghent", "description": nil},
		},
		"domainPurchasesEnabled": true,
	}
}

// LastBody returns the last request body of "METHOD template".
func (s *Server) LastBody(key string) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bodies[key]
}

// SetNoDeleteRoute makes DELETE /services/{id} unknown (an API before
// platform PR #131), or known again.
func (s *Server) SetNoDeleteRoute(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.NoDeleteRoute = on
}

// Count returns how often "METHOD template" was requested.
func (s *Server) Count(key string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Requests[key]
}

// DropAllRecords deletes every DNS record, as a change outside Terraform would.
func (s *Server) DropAllRecords() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range s.records {
		s.records[k] = nil
	}
}

func withProduct(sv map[string]any, id, name string) map[string]any {
	sv["productId"], sv["productName"] = id, name
	return sv
}
