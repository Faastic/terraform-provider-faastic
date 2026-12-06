// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package mockapi

import (
	"fmt"
	"sort"
	"strings"
)

// lbState is one load balancer: its listeners ("services") and targets.
type lbState struct {
	algorithm string
	ipv4      string
	// networkID / privateAddress: ordered on a private network (platform PR #136).
	networkID      string
	privateAddress string
	services       []map[string]any
	targets        []map[string]any
}

const acmePort = 8402

func privateNetworkOf(lb *lbState) any {
	if lb.networkID == "" {
		return nil
	}
	return map[string]any{"id": lb.networkID, "address": lb.privateAddress}
}

func managedRefused(cur map[string]any) *apiErr {
	if cur["managedBy"] == nil || cur["managedBy"] == "" {
		return nil
	}
	return errConflictReason("managed_by_kubernetes", "This listener is managed by Kubernetes: change the Service in the cluster")
}

func (s *Server) lbView(id string) map[string]any {
	lb := s.lbs[id]
	svcs := append([]map[string]any{}, lb.services...)
	sort.Slice(svcs, func(i, j int) bool { return num(svcs[i]["listenPort"]) < num(svcs[j]["listenPort"]) })
	tgts := make([]map[string]any, 0, len(lb.targets))
	for _, t := range lb.targets {
		v := map[string]any{}
		for k, x := range t {
			v[k] = x
		}
		if t["kind"] == "server" {
			v["label"] = s.labelOf(str(t, "targetServiceId"))
			v["resolvedAddress"] = "198.51.100.20"
		} else {
			v["label"] = t["address"]
			v["resolvedAddress"] = t["address"]
		}
		v["health"] = "UP"
		tgts = append(tgts, v)
	}
	return map[string]any{
		"serviceId": id, "algorithm": lb.algorithm, "ipv4": lb.ipv4, "configVersion": 2, "appliedVersion": 2,
		"appliedAt": "2026-12-05T10:00:00.000Z", "applyError": nil, "inSync": true,
		"services": svcs, "targets": tgts, "privateNetwork": privateNetworkOf(lb),
		"limits": map[string]any{"maxServices": 5, "maxTargets": 10, "maxCertificates": 4, "maxConnections": 10000},
		"health": nil,
	}
}

func (s *Server) labelOf(id string) string {
	for _, sv := range s.services {
		if sv["id"] == id {
			return str(sv, "label")
		}
	}
	return id[:8]
}

func num(v any) int64 {
	f, _ := v.(float64)
	if i, ok := v.(int64); ok {
		return i
	}
	if i, ok := v.(int); ok {
		return int64(i)
	}
	return int64(f)
}

func boolOr(m map[string]any, k string, def bool) bool {
	if b, ok := m[k].(bool); ok {
		return b
	}
	return def
}

// healthCheck mirrors lb/model.ts healthCheck(): defaults per protocol.
func healthCheck(raw any, protocol string) (map[string]any, *apiErr) {
	h, _ := raw.(map[string]any)
	if h == nil {
		h = map[string]any{}
	}
	proto := "http"
	if p := str(h, "protocol"); p == "tcp" || p == "http" {
		proto = p
	} else if protocol == "tcp" {
		proto = "tcp"
	}
	out := map[string]any{"protocol": proto, "intervalS": int64(10), "timeoutS": int64(5), "retries": int64(3)}
	for k, lim := range map[string][2]int64{"intervalS": {2, 60}, "timeoutS": {1, 30}, "retries": {1, 10}} {
		if v, ok := h[k]; ok {
			n := num(v)
			if n < lim[0] || n > lim[1] {
				return nil, errInvalid(fmt.Sprintf("Health check %s must be %d-%d", k, lim[0], lim[1]))
			}
			out[k] = n
		}
	}
	if proto == "http" {
		p := "/"
		if v, ok := h["path"].(string); ok {
			p = v
		}
		if !strings.HasPrefix(p, "/") || strings.ContainsAny(p, " \"") {
			return nil, errInvalid("Health check path must start with / and contain no spaces or quotes")
		}
		out["path"] = p
		if e, ok := h["expectStatus"].(string); ok && e != "" {
			out["expectStatus"] = strings.ToLower(e)
		}
	}
	return out, nil
}

func (s *Server) certIDs(raw any, protocol string) ([]any, *apiErr) {
	if protocol != "https" {
		return []any{}, nil
	}
	list, _ := raw.([]any)
	if len(list) == 0 {
		return nil, errInvalid("An HTTPS service needs at least one certificate")
	}
	for _, id := range list {
		if s.certs[fmt.Sprint(id)] == nil {
			return nil, errInvalid("Certificate not found")
		}
	}
	return list, nil
}

func portOf(v any, what string) (int64, *apiErr) {
	n := num(v)
	if n < 1 || n > 65535 {
		return 0, errInvalid(what + " must be a port number (1-65535)")
	}
	return n, nil
}

func (s *Server) portFree(lb *lbState, port int64, selfID string) *apiErr {
	for _, o := range lb.services {
		if o["id"] != selfID && num(o["listenPort"]) == port {
			return errConflict(fmt.Sprintf("Port %d is already used by another service", port))
		}
	}
	return nil
}

// AddManagedListener adds a listener owned by Kubernetes (platform PR #110),
// as a cluster's load balancer controller would.
func (s *Server) AddManagedListener(port int64) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := newID()
	s.lbs[LoadBalancerID].services = append(s.lbs[LoadBalancerID].services, map[string]any{
		"id": id, "protocol": "tcp", "listenPort": port, "destinationPort": 30000 + port%1000, "httpRedirect": false,
		"stickySessions": false, "proxyProtocol": false, "certificateIds": []any{},
		"healthCheck": map[string]any{"protocol": "tcp", "intervalS": 10, "timeoutS": 5, "retries": 3},
		"managedBy":   fmt.Sprintf("k8s:default/web/%d", port), "createdAt": "2026-12-05T10:00:00.000Z",
	})
	return id
}

// routeLB serves the load balancer routes; ok is false for any other route.
func (s *Server) routeLB(tmpl string, seg []string, body map[string]any) (int, any, *apiErr, bool) {
	lbOf := func() (*lbState, *apiErr) {
		if !s.isType(seg[1], "load_balancer") {
			return nil, errNotFound("Service not found")
		}
		return s.lbs[seg[1]], nil
	}
	done := func(st int, out any, e *apiErr) (int, any, *apiErr, bool) { return st, out, e, true }
	switch tmpl {
	case "GET load-balancers":
		out := []any{}
		for id, lb := range s.lbs {
			out = append(out, map[string]any{"serviceId": id, "status": "active", "product": "LB S", "label": s.labelOf(id),
				"ipv4": lb.ipv4, "inSync": true, "applyError": nil, "targetsUp": len(lb.targets), "targetsTotal": len(lb.targets)})
		}
		return done(200, out, nil)
	case "GET services/:id/lb":
		if _, e := lbOf(); e != nil {
			return done(0, nil, e)
		}
		return done(200, s.lbView(seg[1]), nil)
	case "PATCH services/:id/lb":
		lb, e := lbOf()
		if e != nil {
			return done(0, nil, e)
		}
		a := str(body, "algorithm")
		if a != "round_robin" && a != "least_connections" && a != "source_ip" {
			return done(0, nil, errInvalid("Algorithm must be round_robin, least_connections or source_ip"))
		}
		lb.algorithm = a
		return done(200, s.lbView(seg[1]), nil)
	case "POST services/:id/lb/apply":
		return done(200, map[string]any{"ok": true}, nil)

	case "POST services/:id/lb/services":
		lb, e := lbOf()
		if e != nil {
			return done(0, nil, e)
		}
		proto := str(body, "protocol")
		if proto != "http" && proto != "https" && proto != "tcp" {
			return done(0, nil, errInvalid("Protocol must be http, https or tcp"))
		}
		lp, e := portOf(body["listenPort"], "Listen port")
		if e != nil {
			return done(0, nil, e)
		}
		if lp == acmePort {
			return done(0, nil, errInvalid(fmt.Sprintf("Port %d is reserved on the load balancer", acmePort)))
		}
		dp := lp
		if v, ok := body["destinationPort"]; ok {
			if dp, e = portOf(v, "Destination port"); e != nil {
				return done(0, nil, e)
			}
		}
		if len(lb.services) >= 5 {
			return done(0, nil, errConflict("Your plan allows 5 services - remove one or upgrade"))
		}
		if e := s.portFree(lb, lp, ""); e != nil {
			return done(0, nil, e)
		}
		hc, e := healthCheck(body["healthCheck"], proto)
		if e != nil {
			return done(0, nil, e)
		}
		certs, e := s.certIDs(body["certificateIds"], proto)
		if e != nil {
			return done(0, nil, e)
		}
		lb.services = append(lb.services, map[string]any{
			"id": newID(), "protocol": proto, "listenPort": lp, "destinationPort": dp,
			"httpRedirect":   proto == "https" && boolOr(body, "httpRedirect", false),
			"stickySessions": boolOr(body, "stickySessions", false), "proxyProtocol": boolOr(body, "proxyProtocol", false),
			"healthCheck": hc, "certificateIds": certs, "managedBy": nil, "createdAt": "2026-12-05T10:00:00.000Z",
		})
		return done(201, s.lbView(seg[1]), nil)
	case "PATCH services/:id/lb/services/:id":
		lb, e := lbOf()
		if e != nil {
			return done(0, nil, e)
		}
		for _, cur := range lb.services {
			if cur["id"] != seg[4] {
				continue
			}
			if e := managedRefused(cur); e != nil {
				return done(0, nil, e)
			}
			proto := str(cur, "protocol")
			if p, ok := body["protocol"].(string); ok {
				proto = p
			}
			if proto != "http" && proto != "https" && proto != "tcp" {
				return done(0, nil, errInvalid("Protocol must be http, https or tcp"))
			}
			lp := num(cur["listenPort"])
			if v, ok := body["listenPort"]; ok {
				if lp, e = portOf(v, "Listen port"); e != nil {
					return done(0, nil, e)
				}
			}
			if e := s.portFree(lb, lp, seg[4]); e != nil {
				return done(0, nil, e)
			}
			if v, ok := body["destinationPort"]; ok {
				dp, e := portOf(v, "Destination port")
				if e != nil {
					return done(0, nil, e)
				}
				cur["destinationPort"] = dp
			}
			rawHC := body["healthCheck"]
			if rawHC == nil {
				rawHC = cur["healthCheck"]
			}
			hc, e := healthCheck(rawHC, proto)
			if e != nil {
				return done(0, nil, e)
			}
			rawCerts := body["certificateIds"]
			if rawCerts == nil {
				rawCerts = cur["certificateIds"]
			}
			certs, e := s.certIDs(rawCerts, proto)
			if e != nil {
				return done(0, nil, e)
			}
			cur["protocol"], cur["listenPort"], cur["healthCheck"], cur["certificateIds"] = proto, lp, hc, certs
			cur["httpRedirect"] = proto == "https" && boolOr(body, "httpRedirect", cur["httpRedirect"] == true)
			cur["stickySessions"] = boolOr(body, "stickySessions", cur["stickySessions"] == true)
			cur["proxyProtocol"] = boolOr(body, "proxyProtocol", cur["proxyProtocol"] == true)
			return done(200, s.lbView(seg[1]), nil)
		}
		return done(0, nil, errNotFound("Service not found"))
	case "DELETE services/:id/lb/services/:id":
		lb, e := lbOf()
		if e != nil {
			return done(0, nil, e)
		}
		for i, cur := range lb.services {
			if cur["id"] == seg[4] {
				if e := managedRefused(cur); e != nil {
					return done(0, nil, e)
				}
				lb.services = append(lb.services[:i:i], lb.services[i+1:]...)
				return done(200, s.lbView(seg[1]), nil)
			}
		}
		return done(0, nil, errNotFound("Service not found"))

	case "POST services/:id/lb/targets":
		lb, e := lbOf()
		if e != nil {
			return done(0, nil, e)
		}
		w := int64(1)
		if v, ok := body["weight"]; ok {
			w = num(v)
		}
		if w < 1 || w > 256 {
			return done(0, nil, errInvalid("Weight must be 1-256"))
		}
		t := map[string]any{"id": newID(), "kind": str(body, "kind"), "targetServiceId": nil, "address": nil,
			"weight": w, "enabled": boolOr(body, "enabled", true), "createdAt": "2026-12-05T10:00:00.000Z"}
		switch str(body, "kind") {
		case "server":
			sid := strings.ToLower(str(body, "serviceId"))
			if !s.isType(sid, "vps") {
				return done(0, nil, errInvalid("Server not found in this organization"))
			}
			for _, o := range lb.targets {
				if o["targetServiceId"] == sid {
					return done(0, nil, errConflict("That target is already added"))
				}
			}
			t["targetServiceId"] = sid
		case "ip":
			a := strings.TrimSpace(str(body, "address"))
			if a == "" || strings.HasPrefix(a, "127.") {
				return done(0, nil, errInvalid("That address can't be a target (loopback, link-local, multicast or reserved)"))
			}
			if a == lb.ipv4 {
				return done(0, nil, errInvalid("The load balancer can't target itself"))
			}
			for _, o := range lb.targets {
				if o["address"] == a {
					return done(0, nil, errConflict("That target is already added"))
				}
			}
			t["address"] = a
		default:
			return done(0, nil, errInvalid("Target kind must be server or ip"))
		}
		if len(lb.targets) >= 10 {
			return done(0, nil, errConflict("Your plan allows 10 targets - remove one or upgrade"))
		}
		lb.targets = append(lb.targets, t)
		return done(201, s.lbView(seg[1]), nil)
	case "PATCH services/:id/lb/targets/:id":
		lb, e := lbOf()
		if e != nil {
			return done(0, nil, e)
		}
		for _, t := range lb.targets {
			if t["id"] != seg[4] {
				continue
			}
			if v, ok := body["weight"]; ok {
				if w := num(v); w < 1 || w > 256 {
					return done(0, nil, errInvalid("Weight must be 1-256"))
				}
				t["weight"] = num(v)
			}
			if v, ok := body["enabled"].(bool); ok {
				t["enabled"] = v
			}
			return done(200, s.lbView(seg[1]), nil)
		}
		return done(0, nil, errNotFound("Target not found"))
	case "DELETE services/:id/lb/targets/:id":
		lb, e := lbOf()
		if e != nil {
			return done(0, nil, e)
		}
		for i, t := range lb.targets {
			if t["id"] == seg[4] {
				lb.targets = append(lb.targets[:i:i], lb.targets[i+1:]...)
				return done(200, s.lbView(seg[1]), nil)
			}
		}
		return done(0, nil, errNotFound("Target not found"))

	case "GET lb-certificates":
		out := sortedValues(s.certs, "name")
		for _, c := range out {
			c["inUse"] = s.certUse(str(c, "id"))
		}
		return done(200, out, nil)
	case "POST lb-certificates":
		name := strings.TrimSpace(str(body, "name"))
		if name == "" || len(name) > 80 {
			return done(0, nil, errInvalid("Give the certificate a name (max 80 characters)"))
		}
		id := newID()
		c := map[string]any{"id": id, "organizationId": OrgID, "name": name, "type": str(body, "type"), "certPem": nil,
			"fingerprint": nil, "notBefore": nil, "notAfter": nil, "lastError": nil, "hasKey": false, "inUse": 0,
			"createdAt": "2026-12-05T10:00:00.000Z", "updatedAt": "2026-12-05T10:00:00.000Z"}
		switch str(body, "type") {
		case "managed":
			raw, _ := body["domains"].([]any)
			if len(raw) == 0 {
				return done(0, nil, errInvalid("Add 1-50 domain names"))
			}
			ds := []any{}
			for _, d := range raw {
				ds = append(ds, strings.ToLower(strings.TrimSpace(fmt.Sprint(d))))
			}
			c["domains"], c["status"] = ds, "pending"
		case "uploaded":
			cert, key := str(body, "certificate"), str(body, "privateKey")
			if !strings.Contains(cert, "BEGIN CERTIFICATE") {
				return done(0, nil, errInvalid("Paste the certificate in PEM format (-----BEGIN CERTIFICATE-----)"))
			}
			if !strings.Contains(key, "PRIVATE KEY") {
				return done(0, nil, errInvalid("Paste the private key in PEM format (unencrypted)"))
			}
			c["domains"], c["status"], c["hasKey"] = []any{"www.example.com"}, "issued", true
			c["certPem"], c["fingerprint"] = strings.TrimSpace(cert)+"\n", "AA:BB:CC"
			c["notBefore"], c["notAfter"] = "2026-12-01T00:00:00.000Z", "2027-03-01T00:00:00.000Z"
		default:
			return done(0, nil, errInvalid("body/type must be equal to one of the allowed values"))
		}
		s.certs[id] = c
		return done(201, c, nil)
	case "PATCH lb-certificates/:id":
		c := s.certs[seg[1]]
		if c == nil {
			return done(0, nil, errNotFound("Certificate not found"))
		}
		c["name"] = strings.TrimSpace(str(body, "name"))
		return done(200, c, nil)
	case "DELETE lb-certificates/:id":
		if s.certs[seg[1]] == nil {
			return done(0, nil, errNotFound("Certificate not found"))
		}
		if n := s.certUse(seg[1]); n > 0 {
			return done(0, nil, errConflict(fmt.Sprintf("This certificate is used by %d load-balancer service(s) - detach it first", n)))
		}
		delete(s.certs, seg[1])
		return done(200, map[string]any{"ok": true}, nil)
	}
	return 0, nil, nil, false
}

func (s *Server) certUse(id string) int {
	n := 0
	for _, lb := range s.lbs {
		for _, sv := range lb.services {
			ids, _ := sv["certificateIds"].([]any)
			for _, x := range ids {
				if fmt.Sprint(x) == id {
					n++
				}
			}
		}
	}
	return n
}

// IssueCertificates marks every pending managed certificate issued, as the
// appliance's ACME run would.
func (s *Server) IssueCertificates() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.certs {
		if c["status"] == "pending" {
			c["status"], c["notAfter"] = "issued", "2027-03-01T00:00:00.000Z"
		}
	}
}
