// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package mockapi

import (
	"slices"
	"strconv"
	"strings"
)

// Shared hosting as platform routes/service-hosting.ts and
// routes/hosting.ts (POST /hosting/order) serve it.

const ProductHostingID = "0b6c1a2e-0000-4000-8000-0000000000d8"

func hostingProduct() map[string]any {
	return map[string]any{"id": ProductHostingID, "slug": "web-s", "type": "shared_hosting", "name": "Web S",
		"availability": map[string]any{"available": true, "unlimited": true},
		"prices":       []any{map[string]any{"period": "monthly", "amountCents": 500, "setupFeeCents": 0, "currency": "EUR"}}}
}

type hostingAcct struct {
	user, domain string
	web          map[string]map[string]any
	mail         map[string]map[string]any
	boxes        map[string]map[string]map[string]any // domain → account → mailbox
	dbs          []map[string]any
	cron         []map[string]any
	nextJob      int
}

func (s *Server) newHosting(id, domain string) {
	h := &hostingAcct{user: "u" + id[:6], domain: domain, web: map[string]map[string]any{}, mail: map[string]map[string]any{},
		boxes: map[string]map[string]map[string]any{}, nextJob: 1}
	h.addWeb(domain, nil, "")
	h.addMail(domain, map[string]any{})
	s.hosting[id] = h
}

func (h *hostingAcct) addWeb(domain string, aliases []any, php string) map[string]any {
	al := []any{"www." + domain}
	al = append(al, aliases...)
	w := map[string]any{"domain": domain, "ip": "192.0.2.80", "aliases": al, "documentRoot": "/home/" + h.user + "/web/" + domain + "/public_html",
		"php": nilIfEmpty(php), "proxyTemplate": "default", "ssl": map[string]any{"enabled": false, "letsEncrypt": false, "force": false, "hsts": false},
		"suspended": false}
	if php == "" {
		w["php"] = "8.3"
	}
	h.web[domain] = w
	return w
}

func (h *hostingAcct) addMail(domain string, b map[string]any) {
	flag := func(k string, def bool) bool {
		if v, ok := b[k].(bool); ok {
			return v
		}
		return def
	}
	h.mail[domain] = map[string]any{"domain": domain, "antispam": flag("antispam", true), "antivirus": flag("antivirus", true),
		"dkim": flag("dkim", true), "rejectSpam": false, "catchall": nil, "rateLimit": nil, "suspended": false}
	h.boxes[domain] = map[string]map[string]any{}
}

// HostingCount reports what a hosting account holds (for tests).
func (s *Server) HostingCount(id string) (web, mail, dbs, cron int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.hosting[id]
	if h == nil {
		return 0, 0, 0, 0
	}
	return len(h.web), len(h.mail), len(h.dbs), len(h.cron)
}

// MailboxPassword reports a mailbox's password (for tests).
func (s *Server) MailboxPassword(id, domain, account string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if h := s.hosting[id]; h != nil {
		if b := h.boxes[domain][account]; b != nil {
			return str(b, "password")
		}
	}
	return ""
}

func (s *Server) routeHosting(tmpl string, seg []string, body map[string]any) (int, any, *apiErr, bool) {
	done := func(st int, out any, e *apiErr) (int, any, *apiErr, bool) { return st, out, e, true }
	method, _, _ := strings.Cut(tmpl, " ")
	if tmpl == "POST hosting/order" {
		return done(s.orderHosting(body))
	}
	if len(seg) < 4 || seg[0] != "services" || seg[2] != "hosting" {
		return 0, nil, nil, false
	}
	sv, h := s.service(seg[1]), s.hosting[seg[1]]
	if sv == nil || h == nil || sv["status"] == "terminated" {
		return done(0, nil, errNotFound("Service not found"))
	}
	if sv["status"] == "pending" {
		return done(0, nil, errInvalid("This hosting account is still being set up"))
	}
	r := seg[3:]
	nf := func(what string) (int, any, *apiErr, bool) { return done(0, nil, errNotFound(what+" not found")) }
	key := method + " " + r[0]
	if len(r) > 1 {
		key += "/" + strings.Join(append([]string{"*"}, r[2:]...), "/")
	}
	switch {
	case key == "GET overview":
		return done(200, map[string]any{"user": h.user, "domain": h.domain, "package": "web-s", "contact": "ops@example.com"}, nil)
	case key == "POST web":
		d := strings.ToLower(str(body, "domain"))
		if h.web[d] != nil {
			return done(0, nil, errConflict("This website already exists"))
		}
		al, _ := body["aliases"].([]any)
		return done(201, h.addWeb(d, al, str(body, "php")), nil)
	case strings.HasPrefix(key, method+" web/*"):
		w := h.web[r[1]]
		if w == nil {
			return nf("Website")
		}
		ssl := w["ssl"].(map[string]any)
		switch key {
		case "GET web/*":
			return done(200, w, nil)
		case "DELETE web/*":
			delete(h.web, r[1])
			return done(204, nil, nil)
		case "PATCH web/*":
			for k, v := range body {
				switch k {
				case "php", "proxyTemplate":
					w[k] = v
				case "forceSsl":
					if v == true && ssl["enabled"] != true {
						return done(0, nil, errInvalid("Turn SSL on first"))
					}
					ssl["force"] = v
				case "hsts":
					ssl["hsts"] = v
				}
			}
			return done(200, w, nil)
		case "POST web/*/aliases":
			w["aliases"] = append(w["aliases"].([]any), str(body, "alias"))
			return done(200, w, nil)
		case "DELETE web/*/aliases/" + strings.Join(r[3:], "/"):
			al := w["aliases"].([]any)
			i := slices.Index(al, any(r[3]))
			if i < 0 {
				return nf("Alias")
			}
			w["aliases"] = slices.Delete(al, i, i+1)
			return done(200, w, nil)
		case "POST web/*/ssl/letsencrypt":
			ssl["enabled"], ssl["letsEncrypt"] = true, true
			return done(200, w, nil)
		case "DELETE web/*/ssl":
			ssl["enabled"], ssl["letsEncrypt"], ssl["force"], ssl["hsts"] = false, false, false, false
			return done(204, nil, nil)
		}
	case key == "POST mail":
		d := strings.ToLower(str(body, "domain"))
		if h.mail[d] != nil {
			return done(0, nil, errConflict("This mail domain already exists"))
		}
		h.addMail(d, body)
		return done(201, h.mail[d], nil)
	case strings.HasPrefix(key, method+" mail/*"):
		m := h.mail[r[1]]
		if m == nil {
			return nf("Mail domain")
		}
		boxes := h.boxes[r[1]]
		switch {
		case key == "GET mail/*":
			out := map[string]any{"accounts": len(boxes)}
			for k, v := range m {
				out[k] = v
			}
			return done(200, out, nil)
		case key == "PATCH mail/*":
			for k, v := range body {
				if k == "catchall" && v == "" {
					v = nil
				}
				if f, ok := v.(float64); ok {
					v = int64(f)
				}
				m[k] = v
			}
			return done(200, m, nil)
		case key == "DELETE mail/*":
			delete(h.mail, r[1])
			delete(h.boxes, r[1])
			return done(204, nil, nil)
		case key == "GET mail/*/dns":
			return done(200, map[string]any{"managed": false, "records": []any{
				map[string]any{"name": "mail." + r[1], "type": "A", "value": "192.0.2.80"},
				map[string]any{"name": r[1], "type": "MX", "value": "10 mail." + r[1]},
				map[string]any{"name": r[1], "type": "TXT", "value": "v=spf1 a mx ip4:192.0.2.80 -all"},
				map[string]any{"name": "mail._domainkey." + r[1], "type": "TXT", "value": "v=DKIM1; k=rsa; p=MIIBmock"},
			}}, nil)
		case key == "POST mail/*/accounts":
			a := str(body, "account")
			if boxes[a] != nil {
				return done(0, nil, errConflict("This mailbox already exists"))
			}
			q := any(nil)
			if f, ok := body["quotaMb"].(float64); ok {
				q = int64(f)
			}
			boxes[a] = map[string]any{"account": a, "address": a + "@" + r[1], "aliases": []any{}, "forwards": []any{}, "forwardOnly": false,
				"autoreply": false, "autoreplyMessage": nil, "quotaMb": q, "suspended": false, "password": str(body, "password")}
			return done(201, boxes[a], nil)
		case len(r) >= 4 && r[2] == "accounts":
			b := boxes[r[3]]
			if b == nil {
				return nf("Mailbox")
			}
			sub := strings.Join(r[4:], "/")
			switch method + " " + sub {
			case "GET ":
				out := map[string]any{}
				for k, v := range b {
					if k != "password" {
						out[k] = v
					}
				}
				return done(200, out, nil)
			case "PATCH ":
				for k, v := range body {
					if f, ok := v.(float64); ok {
						v = int64(f)
					}
					b[k] = v
				}
				return done(200, b, nil)
			case "DELETE ":
				delete(boxes, r[3])
				return done(204, nil, nil)
			case "POST forwards":
				b["forwards"] = append(b["forwards"].([]any), str(body, "to"))
				return done(200, b, nil)
			case "PUT autoreply":
				b["autoreplyMessage"], b["autoreply"] = body["message"], body["message"] != nil
				return done(204, nil, nil)
			}
			if method == "DELETE" && len(r) == 6 && r[4] == "forwards" {
				fw := b["forwards"].([]any)
				i := slices.Index(fw, any(r[5]))
				if i < 0 {
					return nf("Forward")
				}
				b["forwards"] = slices.Delete(fw, i, i+1)
				return done(200, b, nil)
			}
		}
	case key == "GET databases":
		return done(200, map[string]any{"items": h.dbs, "types": []any{"mysql", "pgsql"}, "prefix": h.user + "_"}, nil)
	case key == "POST databases":
		name := h.user + "_" + str(body, "name")
		for _, d := range h.dbs {
			if d["name"] == name {
				return done(0, nil, errConflict("This database already exists"))
			}
		}
		d := map[string]any{"name": name, "user": h.user + "_" + firstOf(str(body, "user"), str(body, "name")), "type": firstOf(str(body, "type"), "mysql"),
			"host": "localhost", "charset": "UTF8", "sizeMb": 0, "suspended": false, "createdAt": "2026-12-06T10:00:00"}
		h.dbs = append(h.dbs, d)
		return done(201, d, nil)
	case key == "PATCH databases/*" || key == "DELETE databases/*":
		for i, d := range h.dbs {
			if d["name"] == r[1] {
				if method == "DELETE" {
					h.dbs = slices.Delete(h.dbs, i, i+1)
					return done(204, nil, nil)
				}
				if u := str(body, "user"); u != "" {
					d["user"] = h.user + "_" + u
				}
				return done(200, d, nil)
			}
		}
		return nf("Database")
	case key == "GET cron":
		return done(200, h.cron, nil)
	case key == "POST cron":
		j := map[string]any{"id": strconv.Itoa(h.nextJob), "suspended": false, "createdAt": "2026-12-06T10:00:00"}
		for _, k := range []string{"min", "hour", "day", "month", "wday", "command"} {
			j[k] = str(body, k)
		}
		h.nextJob++
		h.cron = append(h.cron, j)
		return done(201, h.cron, nil)
	case key == "PATCH cron/*" || key == "DELETE cron/*":
		for i, j := range h.cron {
			if j["id"] == r[1] {
				if method == "DELETE" {
					h.cron = slices.Delete(h.cron, i, i+1)
					return done(204, nil, nil)
				}
				for k, v := range body {
					j[k] = v
				}
				return done(200, j, nil)
			}
		}
		return nf("Cron job")
	}
	return done(0, nil, errNotFound("Route not found"))
}

func (s *Server) orderHosting(body map[string]any) (int, any, *apiErr) {
	if body["acceptTerms"] != true {
		return 0, nil, errInvalid("Accept the Terms of Service (acceptTerms: true) to order")
	}
	if str(body, "productId") != ProductHostingID && str(body, "productSlug") != "web-s" {
		return 0, nil, errNotFound("Product not found")
	}
	if str(body, "domainMode") != "existing" {
		return 0, nil, errInvalid("mock: only domainMode existing")
	}
	project := firstOf(str(body, "projectId"), DefaultProjectID)
	if s.projects[project] == nil {
		return 0, nil, errNotFound("Project not found")
	}
	if e := s.charge(str(body, "payWith"), 500, 0); e != nil {
		return 0, nil, e
	}
	domain := strings.ToLower(str(body, "domain"))
	sv := s.newService("shared_hosting", firstOf(str(body, "label"), domain), project, ProductHostingID, "Web S", str(body, "payWith"))
	s.newHosting(str(sv, "id"), domain)
	return 201, map[string]any{"service": map[string]any{"id": sv["id"], "type": "shared_hosting", "status": "pending"}, "domain": nil,
		"invoice": nil, "checkoutUrl": nil, "credit": map[string]any{"chargedMicros": 0, "balanceMicros": s.billing.balanceMicros}}, nil
}
