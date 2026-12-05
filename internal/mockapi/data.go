// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package mockapi

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Managed databases and S3 (/services/{id}/data), as platform PR #131
// serves them.

const (
	ProductPostgresID = "0b6c1a2e-0000-4000-8000-0000000000d3"
	ProductValkeyID   = "0b6c1a2e-0000-4000-8000-0000000000d4"
	ProductS3ID       = "0b6c1a2e-0000-4000-8000-0000000000d5"
	ProductLBID       = "0b6c1a2e-0000-4000-8000-0000000000d6"
)

type dataInst struct {
	engine, version, mode, state, networkID, ipv4 string
	pendingReads                                  int
	diskGb                                        int64
	publicAccess                                  map[string]any
	maintenance, backupSettings                   map[string]any
	params                                        map[string]any
	users                                         []map[string]any
	dbs                                           []map[string]any
	adminSecret                                   string
	tasks                                         int
}

var dataNameRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)

func (s *Server) newDataInstance(id string, product, body map[string]any) {
	spec, _ := product["spec"].(map[string]any)
	engine := str(spec, "engine")
	version := str(body, "version")
	if version == "" {
		version = map[string]string{"postgres": "18", "valkey": "9.1", "garage": "2.4"}[engine]
	}
	mode := ""
	if engine == "valkey" {
		mode = firstOf(str(body, "mode"), "durable")
	}
	s.data[id] = &dataInst{
		engine: engine, version: version, mode: mode, state: "provisioning", pendingReads: 1, networkID: str(body, "networkId"),
		ipv4: fmt.Sprintf("198.51.100.%d", 100+len(s.data)), diskGb: 20,
		publicAccess:   map[string]any{"enabled": false, "allowlist": []any{}, "allowAnySource": false},
		maintenance:    map[string]any{"dayOfWeek": 0, "hour": 3},
		backupSettings: map[string]any{"hour": 2, "keepDaily": 7},
		params:         map[string]any{}, adminSecret: "admin-secret-" + id[:4],
	}
}

func firstOf(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

func (s *Server) dataView(id string) map[string]any {
	d := s.data[id]
	users := []any{}
	for _, u := range d.users {
		users = append(users, u)
	}
	var priv any
	if n := s.networks[d.networkID]; n != nil {
		ip := strings.SplitN(str(n, "cidr"), "/", 2)[0]
		priv = map[string]any{"address": ip[:strings.LastIndex(ip, ".")+1] + "50",
			"network": map[string]any{"id": n["id"], "name": n["name"], "cidr": n["cidr"]}}
	}
	var pub any
	if d.publicAccess["enabled"] == true {
		pub = map[string]any{"address": d.ipv4}
	}
	port := map[string]int{"postgres": 5432, "valkey": 6379, "garage": 3900}[d.engine]
	admin := "faastic_admin"
	if d.engine == "garage" {
		admin = "GK" + strings.ToUpper(id[:8])
	}
	return map[string]any{
		"serviceId": id, "productId": nil, "label": s.labelOf(id), "engine": d.engine, "version": d.version,
		"versions": []any{d.version}, "state": d.state, "mode": nilIfEmpty(d.mode),
		"plan": map[string]any{"vcpu": 1, "ramMb": 2048, "diskGb": d.diskGb}, "region": "be-ghe-1",
		"endpoints": map[string]any{"private": priv, "public": pub, "ipv4": d.ipv4, "ports": []any{port}},
		"adminUser": admin, "parameters": d.params, "publicAccess": d.publicAccess, "maintenance": d.maintenance,
		"engineVersion": d.version + ".1", "backupSettings": d.backupSettings, "users": users,
		"inSync": true, "applyError": nil, "caAvailable": true,
	}
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (s *Server) connection(id string) map[string]any {
	v := s.dataView(id)
	d := s.data[id]
	port := v["endpoints"].(map[string]any)["ports"].([]any)[0]
	info := func(host string) map[string]any {
		return map[string]any{"host": host, "port": port,
			"lines": []any{map[string]any{"label": "URI", "value": fmt.Sprintf("%s://faastic_admin:PASSWORD@%s:%v/", d.engine, host, port)}},
			"notes": []any{"TLS is required"}}
	}
	out := map[string]any{"private": nil, "public": nil, "caPem": "-----BEGIN CERTIFICATE-----\nMOCK\n-----END CERTIFICATE-----\n"}
	if p, ok := v["endpoints"].(map[string]any)["private"].(map[string]any); ok {
		out["private"] = info(str(p, "address"))
	}
	if d.publicAccess["enabled"] == true {
		out["public"] = info(d.ipv4)
	}
	return out
}

// routeData serves /services/{id}/data; ok is false for any other route.
func (s *Server) routeData(tmpl string, seg []string, body map[string]any) (int, any, *apiErr, bool) {
	if len(seg) < 3 || seg[0] != "services" || seg[2] != "data" {
		return 0, nil, nil, false
	}
	done := func(st int, out any, e *apiErr) (int, any, *apiErr, bool) { return st, out, e, true }
	id := seg[1]
	sv := s.service(id)
	d := s.data[id]
	if sv == nil || d == nil {
		return done(0, nil, errNotFound("Service not found"))
	}
	if sv["status"] == "terminated" || sv["status"] == "terminating" {
		return done(0, nil, errInvalid("This instance has been deleted"))
	}
	ready := func() *apiErr {
		if d.state != "available" {
			return &apiErr{status: 409, code: "conflict", msg: "The instance is still being set up - try again in a minute"}
		}
		return nil
	}
	switch tmpl {
	case "GET services/:id/data":
		if d.state == "provisioning" && sv["status"] == "active" {
			if d.pendingReads > 0 {
				d.pendingReads--
			} else {
				d.state = "available"
			}
		}
		return done(200, s.dataView(id), nil)
	case "GET services/:id/data/connection":
		return done(200, s.connection(id), nil)
	case "GET services/:id/data/instance-credentials":
		if e := ready(); e != nil {
			return done(0, nil, e)
		}
		return done(200, map[string]any{"user": s.dataView(id)["adminUser"], "secret": d.adminSecret}, nil)
	case "PUT services/:id/data/public-access":
		if e := ready(); e != nil {
			return done(0, nil, e)
		}
		list, _ := body["allowlist"].([]any)
		if body["enabled"] == true && len(list) == 0 && body["allowAnySource"] != true && d.engine != "garage" {
			return done(0, nil, errInvalid("Add at least one allowed source, or allow any source explicitly"))
		}
		if list == nil {
			list = []any{}
		}
		d.publicAccess = map[string]any{"enabled": body["enabled"] == true, "allowlist": list, "allowAnySource": body["allowAnySource"] == true}
		return done(200, s.dataView(id), nil)
	case "PUT services/:id/data/maintenance":
		d.maintenance = map[string]any{"dayOfWeek": body["dayOfWeek"], "hour": body["hour"]}
		return done(200, s.dataView(id), nil)
	case "PUT services/:id/data/backup-settings":
		d.backupSettings = map[string]any{"hour": body["hour"], "keepDaily": body["keepDaily"]}
		return done(200, s.dataView(id), nil)
	case "PATCH services/:id/data/parameters":
		for k, v := range body {
			if d.engine != "postgres" || !map[string]bool{"work_mem": true, "max_connections": true, "jit": true, "timezone": true}[k] {
				return done(0, nil, errInvalid(k+" isn't a parameter you can change"))
			}
			if v == nil {
				delete(d.params, k)
			} else {
				d.params[k] = v
			}
		}
		return done(200, s.dataView(id), nil)
	case "GET services/:id/data/storage":
		return done(200, map[string]any{"baseGb": 20, "extraGb": d.diskGb - 20, "totalGb": d.diskGb, "unitGb": 10, "unitMonthlyCents": 100,
			"currency": "EUR", "maxUnits": 10, "usedUnits": (d.diskGb - 20) / 10, "offeringId": "o", "maxDiskGb": 120}, nil)
	case "POST services/:id/data/storage":
		d.diskGb += int64(num(body["units"])) * 10
		return done(201, map[string]any{"added": num(body["units"]), "totalGb": d.diskGb, "unitGb": 10}, nil)
	case "POST services/:id/data/users":
		if e := ready(); e != nil {
			return done(0, nil, e)
		}
		name, role := str(body, "name"), str(body, "role")
		if !dataNameRe.MatchString(name) {
			return done(0, nil, errInvalid("A user name is lowercase letters, digits and _"))
		}
		if role != "readwrite" && role != "readonly" && role != "owner" {
			return done(0, nil, errInvalid("Pick one of: readwrite, readonly"))
		}
		for _, u := range d.users {
			if u["name"] == name {
				return done(0, nil, errConflict("There already is a user called "+name))
			}
		}
		scope, _ := body["scope"].(map[string]any)
		if scope == nil {
			scope = map[string]any{}
		}
		u := map[string]any{"name": name, "role": role, "scope": scope, "accessKeyId": nil}
		if d.engine == "garage" {
			u["accessKeyId"] = "GK" + strings.ToUpper(newID()[:12])
		}
		d.users = append(d.users, u)
		d.tasks++
		return done(201, map[string]any{"user": u, "secret": fmt.Sprintf("pw-%s-%d", name, d.tasks), "accessKeyId": u["accessKeyId"], "connection": nil}, nil)
	case "GET services/:id/data/databases":
		return done(200, s.dataDBs(d), nil)
	case "POST services/:id/data/databases":
		if e := ready(); e != nil {
			return done(0, nil, e)
		}
		name := str(body, "name")
		if d.engine == "valkey" {
			return done(0, nil, errInvalid("Valkey has no databases to create"))
		}
		for _, x := range d.dbs {
			if x["name"] == name {
				return done(0, nil, errConflict("There already is a database called "+name))
			}
		}
		d.dbs = append(d.dbs, map[string]any{"name": name, "bytes": 8192})
		return done(201, s.dataDBs(d), nil)
	}
	if len(seg) >= 5 && seg[3] == "users" {
		idx := -1
		for i, u := range d.users {
			if u["name"] == seg[4] {
				idx = i
			}
		}
		if idx < 0 {
			return done(0, nil, errNotFound("User not found"))
		}
		if len(seg) == 6 && seg[5] == "rotate" && strings.HasPrefix(tmpl, "POST") {
			d.tasks++
			u := d.users[idx]
			if d.engine == "garage" {
				u["accessKeyId"] = "GK" + strings.ToUpper(newID()[:12])
			}
			return done(200, map[string]any{"user": u, "secret": fmt.Sprintf("pw-%s-%d", seg[4], d.tasks), "accessKeyId": u["accessKeyId"]}, nil)
		}
		if len(seg) == 5 && strings.HasPrefix(tmpl, "DELETE") {
			d.users = append(d.users[:idx:idx], d.users[idx+1:]...)
			return done(204, nil, nil)
		}
	}
	if len(seg) == 5 && seg[3] == "databases" && strings.HasPrefix(tmpl, "DELETE") {
		for i, x := range d.dbs {
			if x["name"] == seg[4] {
				d.dbs = append(d.dbs[:i:i], d.dbs[i+1:]...)
				return done(204, nil, nil)
			}
		}
		return done(0, nil, errNotFound("Database not found"))
	}
	return 0, nil, nil, false
}

func (s *Server) dataDBs(d *dataInst) []any {
	out := []any{}
	sort.Slice(d.dbs, func(i, j int) bool { return str(d.dbs[i], "name") < str(d.dbs[j], "name") })
	for _, x := range d.dbs {
		out = append(out, x)
	}
	return out
}

// DataUserCount returns how many users the instance has.
func (s *Server) DataUserCount(id string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d := s.data[id]; d != nil {
		return len(d.users)
	}
	return -1
}

// DataInstanceState returns the state of a data instance ("" if none).
func (s *Server) DataInstanceState(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d := s.data[id]; d != nil {
		return d.state
	}
	return ""
}
