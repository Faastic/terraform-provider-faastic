// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package mockapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

// The mock of ordering on credit (platform PR #128), the service lifecycle
// (DELETE /services/{id}, platform PLAN P4) and the day-2 routes of servers
// and domains.

type idemEntry struct {
	hash   string
	status int
	body   any
}

type vmState struct {
	power string
	ipv6  bool
	keys  []string
	ptr   string
	ip    string
	pwd   string
}

type domainState struct {
	nameservers []string
	locked      bool
	autoRenew   bool
	contacts    map[string]string // role → saved contact id
	expiresAt   string
}

type billingState struct {
	idem         map[string]idemEntry
	subs         []map[string]any
	vms          map[string]*vmState
	domains      map[string]*domainState
	pendingPolls map[string]int
	// terminatingPolls: reads of a terminating service before it is terminated.
	terminatingPolls map[string]int
	balanceMicros    int64
	// postpaid is the organization's mode (credit design step 9).
	postpaid             bool
	postpaidLimitReached bool
	failProvisioning     bool
}

func newBillingState() billingState {
	b := billingState{
		idem: map[string]idemEntry{}, vms: map[string]*vmState{}, domains: map[string]*domainState{},
		pendingPolls: map[string]int{}, terminatingPolls: map[string]int{}, balanceMicros: 100_000_000,
	}
	for _, id := range []string{ServerID, Server2ID, DomainServiceID, LoadBalancerID} {
		b.subs = append(b.subs, sub(id, "manual"))
	}
	b.vms[ServerID] = &vmState{power: "running", keys: []string{"ssh-ed25519 AAAAC3Nza old@example"}, ip: "198.51.100.20", ptr: "web-1.example.com", pwd: "initial-1"}
	b.vms[Server2ID] = &vmState{power: "running", ip: "198.51.100.21"}
	b.domains[DomainServiceID] = &domainState{nameservers: []string{"ns1.faastic.net", "ns2.faastic.net"}, locked: true,
		autoRenew: true, contacts: map[string]string{}, expiresAt: "2027-05-01T00:00:00.000Z"}
	return b
}

func sub(serviceID, mode string) map[string]any {
	return map[string]any{
		"id": newID(), "serviceId": serviceID, "period": "monthly", "status": "active", "cancelAtPeriodEnd": false,
		"billingMode": mode, "currentPeriodEnd": "2027-01-01T00:00:00.000Z", "paidThrough": "2027-01-01T00:00:00.000Z",
	}
}

func hashBody(path string, body map[string]any) string {
	b, _ := json.Marshal(body) // map keys are sorted by encoding/json
	h := sha256.Sum256(append([]byte(path+"\n"), b...))
	return hex.EncodeToString(h[:])
}

// SetCreditBalance sets the organization's credit, in micros (EUR × 10⁶).
func (s *Server) SetCreditBalance(micros int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.billing.balanceMicros = micros
}

// SetPostpaid switches the organization to post-pay; limitReached makes
// every post-pay order answer 402 limit_reached.
func (s *Server) SetPostpaid(on, limitReached bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.billing.postpaid, s.billing.postpaidLimitReached = on, limitReached
}

// FailProvisioning makes every new order's provisioning fail.
func (s *Server) FailProvisioning() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.billing.failProvisioning = true
}

// ServiceCount counts the services that are not terminated, of a type.
func (s *Server) ServiceCount(typ string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, sv := range s.services {
		if sv["type"] == typ && sv["status"] != "terminated" {
			n++
		}
	}
	return n
}

// SetPower changes a server's power state, as the portal would.
func (s *Server) SetPower(id, state string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.billing.vms[id].power = state
}

func (s *Server) service(id string) map[string]any {
	for _, sv := range s.services {
		if strings.EqualFold(str(sv, "id"), id) && sv["status"] != "terminated" {
			return sv
		}
	}
	return nil
}

func (s *Server) subOf(id string) map[string]any {
	for _, sb := range s.billing.subs {
		if sb["serviceId"] == id {
			return sb
		}
	}
	return nil
}

func eur(micros int64) string { return fmt.Sprintf("%.2f", float64(micros)/1e6) }

// charge applies the platform's credit rules: 24 hours of a service's
// monthly price plus anything charged at once must be covered.
func (s *Server) charge(payWith string, hourlyMonthlyCents, upfrontCents int64) *apiErr {
	switch payWith {
	case "credit":
		required := hourlyMonthlyCents*10_000*24/730 + upfrontCents*10_000
		if s.billing.balanceMicros < required {
			return &apiErr{status: 402, code: "insufficient_credit",
				msg: fmt.Sprintf("Not enough credit: this order needs %s EUR (24 hours of its services plus anything charged at once), the balance is %s. Top up %s or more.",
					eur(required), eur(s.billing.balanceMicros), eur(required-s.billing.balanceMicros)),
				details: map[string]any{"balanceMicros": s.billing.balanceMicros, "requiredMicros": required,
					"shortfallMicros": required - s.billing.balanceMicros, "currency": "EUR"}}
		}
		s.billing.balanceMicros -= upfrontCents * 10_000
	case "postpaid":
		if !s.billing.postpaid {
			return errInvalid("This organization is not on post-pay")
		}
		if s.billing.postpaidLimitReached {
			return &apiErr{status: 402, code: "limit_reached", msg: "Post-pay limit reached: 1000.00 EUR of 1000.00 EUR used",
				details: map[string]any{"limitMicros": 1_000_000_000, "usedMicros": 1_000_000_000, "currency": "EUR"}}
		}
	default:
		return errInvalid("body/payWith must be equal to one of the allowed values")
	}
	return nil
}

func (s *Server) newService(typ, label, projectID, productID, productName, payWith string) map[string]any {
	id := newID()
	sv := svc(id, typ, label, nil)
	sv["status"], sv["productId"], sv["productName"] = "pending", productID, productName
	sv["nextDueDate"], sv["paidThrough"] = nil, nil
	if p := s.projects[projectID]; p != nil {
		sv["project"] = map[string]any{"id": projectID, "slug": p["slug"], "name": p["name"]}
	}
	s.services = append(s.services, sv)
	// Like the platform: post-pay is the organization's mode; its services' subscriptions are "credit".
	mode := payWith
	if mode == "postpaid" {
		mode = "credit"
	}
	s.billing.subs = append(s.billing.subs, sub(id, mode))
	s.billing.pendingPolls[id] = 1
	return sv
}

func (s *Server) routeBilling(tmpl string, seg []string, body map[string]any) (int, any, *apiErr, bool) {
	done := func(st int, out any, e *apiErr) (int, any, *apiErr, bool) { return st, out, e, true }
	svcOr404 := func() (map[string]any, *apiErr) {
		if sv := s.service(seg[1]); sv != nil {
			return sv, nil
		}
		return nil, errNotFound("Service not found")
	}
	vmOr404 := func() (*vmState, *apiErr) {
		sv, e := svcOr404()
		if e != nil {
			return nil, e
		}
		if sv["type"] != "vps" {
			return nil, errInvalid("This isn't a server")
		}
		return s.billing.vms[str(sv, "id")], nil
	}
	switch tmpl {
	case "POST orders":
		if body["acceptTerms"] != true {
			return done(0, nil, errInvalid("Accept the Terms of Service (acceptTerms: true) to order"))
		}
		var product map[string]any
		for _, p := range catalog()["products"].([]any) {
			if pm := p.(map[string]any); (str(body, "productId") != "" && pm["id"] == str(body, "productId")) ||
				(str(body, "productSlug") != "" && pm["slug"] == str(body, "productSlug")) {
				product = pm
			}
		}
		if product == nil || s.projects[str(body, "projectId")] == nil {
			return done(0, nil, errNotFound("Product or project not found"))
		}
		if n := str(body, "networkId"); n != "" && s.networks[n] == nil {
			return done(0, nil, errNotFound("Network not found"))
		}
		monthly := int64(product["prices"].([]any)[0].(map[string]any)["amountCents"].(int))
		if e := s.charge(str(body, "payWith"), monthly, 0); e != nil {
			return done(0, nil, e)
		}
		sv := s.newService(str(product, "type"), str(body, "label"), str(body, "projectId"), str(product, "id"), str(product, "name"), str(body, "payWith"))
		switch str(product, "type") {
		case "vps":
			vm := &vmState{power: "running", ip: fmt.Sprintf("198.51.100.%d", 30+len(s.services)), pwd: "initial-" + str(sv, "id")[:4]}
			if k := strings.TrimSpace(str(body, "sshKey")); k != "" {
				vm.keys = strings.Split(k, "\n")
			}
			s.billing.vms[str(sv, "id")] = vm
		case "database", "object_storage":
			s.newDataInstance(str(sv, "id"), product, body)
		case "load_balancer":
			lb := &lbState{algorithm: "round_robin", ipv4: fmt.Sprintf("203.0.113.%d", 20+len(s.lbs))}
			if n := str(body, "networkId"); n != "" {
				lb.networkID, lb.privateAddress = n, fmt.Sprintf("10.20.0.%d", 50+len(s.lbs))
			}
			s.lbs[str(sv, "id")] = lb
		}
		return done(201, map[string]any{"service": map[string]any{"id": sv["id"], "type": sv["type"], "status": "pending"}, "invoice": nil, "checkoutUrl": nil,
			"credit": map[string]any{"chargedMicros": 0, "balanceMicros": s.billing.balanceMicros}}, nil)
	case "POST domains/order":
		if body["acceptTerms"] != true {
			return done(0, nil, errInvalid("Accept the Terms of Service (acceptTerms: true) to order"))
		}
		name := strings.ToLower(str(body, "domain"))
		for _, sv := range s.services {
			if sv["type"] == "domain" && sv["label"] == name && sv["status"] != "terminated" {
				return done(0, nil, errConflict("This domain is already in your account"))
			}
		}
		years := int64(1)
		if y, ok := body["years"].(float64); ok {
			years = int64(y)
		}
		if e := s.charge(str(body, "payWith"), 0, 900*years); e != nil {
			return done(0, nil, e)
		}
		project := str(body, "projectId")
		if project == "" {
			project = DefaultProjectID
		}
		sv := s.newService("domain", name, project, "0b6c1a2e-0000-4000-8000-0000000000d2", ".be domain", str(body, "payWith"))
		s.billing.domains[str(sv, "id")] = &domainState{nameservers: []string{"ns1.faastic.net", "ns2.faastic.net"}, locked: true,
			autoRenew: true, contacts: map[string]string{}, expiresAt: fmt.Sprintf("%d-12-05T00:00:00.000Z", 2026+years)}
		return done(201, map[string]any{"service": map[string]any{"id": sv["id"], "type": "domain", "status": "pending"}, "invoice": nil, "checkoutUrl": nil,
			"credit": map[string]any{"chargedMicros": 900 * years * 10_000, "balanceMicros": s.billing.balanceMicros}}, nil)
	case "GET services/:id/status":
		sv, e := svcOr404()
		if e != nil {
			return done(0, nil, e)
		}
		id := str(sv, "id")
		prov := "done"
		if n, ok := s.billing.pendingPolls[id]; ok {
			if n > 0 {
				s.billing.pendingPolls[id]--
				prov = "in_progress"
			} else if s.billing.failProvisioning {
				prov = "failed"
			} else {
				delete(s.billing.pendingPolls, id)
				sv["status"] = "active"
				sv["paidThrough"] = nil
			}
		}
		return done(200, map[string]any{"service": map[string]any{"id": id, "type": sv["type"], "status": sv["status"]},
			"provisioning": prov, "invoice": nil, "subscription": nil}, nil)
	case "GET subscriptions":
		return done(200, s.billing.subs, nil)
	case "DELETE services/:id":
		sv, e := svcOr404()
		if e != nil {
			return done(0, nil, e)
		}
		// Platform PR #131: 202 terminating (also when repeated), 200 once
		// terminated; 409 conflict with details.reason.
		if s.NoDeleteRoute {
			return done(0, nil, errNotFound("Route not found"))
		}
		id := str(sv, "id")
		switch sv["status"] {
		case "terminated":
			return done(200, map[string]any{"id": id, "status": "terminated"}, nil)
		case "terminating":
			return done(202, map[string]any{"id": id, "status": "terminating"}, nil)
		}
		if sv["type"] == "domain" {
			return done(0, nil, errConflictReason("domain_not_deletable", "Domains aren't deleted at the registry - turn auto-renew off and let it expire"))
		}
		if sv["protection"].(map[string]any)["delete"] == true {
			return done(0, nil, errConflictReason("delete_protected", "This service has delete protection on - turn it off first"))
		}
		sb := s.subOf(id)
		if sb == nil || (sb["billingMode"] != "credit" && sb["billingMode"] != "postpaid") {
			return done(0, nil, errConflictReason("subscription_service",
				"This service is a subscription paid by invoice - cancel it in the portal; it ends at the end of the paid period"))
		}
		sv["status"] = "terminating"
		sb["status"] = "cancelled"
		s.billing.terminatingPolls[id] = 1
		return done(202, map[string]any{"id": id, "status": "terminating"}, nil)
	case "PATCH services/:id/protection":
		sv, e := svcOr404()
		if e != nil {
			return done(0, nil, e)
		}
		p := sv["protection"].(map[string]any)
		for _, k := range []string{"delete", "rebuild"} {
			if v, ok := body[k].(bool); ok {
				p[k] = v
			}
		}
		return done(200, p, nil)
	case "PUT services/:id/labels":
		sv, e := svcOr404()
		if e != nil {
			return done(0, nil, e)
		}
		labels := map[string]string{}
		raw, _ := body["labels"].(map[string]any)
		for k, v := range raw {
			labels[k] = fmt.Sprint(v)
		}
		sv["labels"] = labels
		return done(200, map[string]any{"labels": labels}, nil)

	case "POST services/:id/power":
		vm, e := vmOr404()
		if e != nil {
			return done(0, nil, e)
		}
		switch str(body, "action") {
		case "start", "reboot", "power_cycle":
			vm.power = "running"
		case "stop":
			vm.power = "stopped"
		default:
			return done(0, nil, errInvalid("body/action must be equal to one of the allowed values"))
		}
		return done(202, map[string]any{"jobId": newID(), "action": str(body, "action")}, nil)
	case "GET services/:id/vm-status":
		vm, e := vmOr404()
		if e != nil {
			return done(0, nil, e)
		}
		return done(200, map[string]any{"status": vm.power, "cpu": 0.01}, nil)
	case "GET services/:id/ipv6":
		vm, e := vmOr404()
		if e != nil {
			return done(0, nil, e)
		}
		return done(200, ipv6View(vm), nil)
	case "PUT services/:id/ipv6":
		vm, e := vmOr404()
		if e != nil {
			return done(0, nil, e)
		}
		vm.ipv6 = true
		return done(200, ipv6View(vm), nil)
	case "DELETE services/:id/ipv6":
		vm, e := vmOr404()
		if e != nil {
			return done(0, nil, e)
		}
		vm.ipv6 = false
		return done(200, ipv6View(vm), nil)
	case "GET services/:id/network":
		vm, e := vmOr404()
		if e != nil {
			return done(0, nil, e)
		}
		var ptr any
		if vm.ptr != "" {
			ptr = vm.ptr
		}
		return done(200, map[string]any{"address": vm.ip, "prefix": 24, "gateway": "198.51.100.1", "ptr": ptr}, nil)
	case "POST services/:id/rdns":
		vm, e := vmOr404()
		if e != nil {
			return done(0, nil, e)
		}
		if vm.ip == "" {
			return done(0, nil, errConflictReason("no_static_ip", "This server has no static IPv4 address to set reverse DNS for"))
		}
		// Like platform PR #136: normalized, recorded at once (GET …/network → ptr), a ticket for the team.
		ptr := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(str(body, "ptr"))), ".")
		if !strings.Contains(ptr, ".") || strings.ContainsAny(ptr, " _/") {
			return done(0, nil, errInvalid("Reverse DNS must be a full host name, like mail.example.com"))
		}
		if vm.ptr == ptr {
			return done(200, map[string]any{"ticketId": nil, "ptr": ptr, "status": "requested", "unchanged": true}, nil)
		}
		vm.ptr = ptr
		s.Requests["rdns ticket"]++
		return done(201, map[string]any{"ticketId": newID(), "ptr": ptr, "status": "requested", "unchanged": false}, nil)
	case "PUT services/:id/name":
		sv, e := svcOr404()
		if e != nil {
			return done(0, nil, e)
		}
		if t := str(sv, "type"); t == "domain" || t == "shared_hosting" {
			return done(0, nil, errConflictReason("name_is_domain", "A domain or hosting account is named by its domain and can't be renamed"))
		}
		name := strings.TrimSpace(str(body, "name"))
		if name == "" || len(name) > 100 {
			return done(0, nil, errInvalid("A name is 1-100 characters, without control characters"))
		}
		sv["label"] = name
		return done(200, map[string]any{"name": name}, nil)
	case "POST subscriptions/:id/change-plan":
		var sb map[string]any
		for _, x := range s.billing.subs {
			if x["id"] == seg[1] {
				sb = x
			}
		}
		if sb == nil {
			return done(0, nil, errNotFound("Subscription not found"))
		}
		sv := s.service(str(sb, "serviceId"))
		var product map[string]any
		for _, p := range catalog()["products"].([]any) {
			if pm := p.(map[string]any); (str(body, "productId") != "" && pm["id"] == str(body, "productId")) ||
				(str(body, "productSlug") != "" && pm["slug"] == str(body, "productSlug")) {
				product = pm
			}
		}
		if sv == nil || product == nil || str(product, "type") != str(sv, "type") {
			return done(0, nil, errNotFound("Product not found"))
		}
		if sb["billingMode"] != "credit" {
			// The invoice path: a checkout for the prorated delta. Terraform must never get here.
			s.Requests["change-plan via invoice"]++
			return done(200, map[string]any{"kind": "upgrade", "prorationCents": 500, "checkoutUrl": "https://pay.example/x"}, nil)
		}
		monthlyOf := func(id any) int64 {
			for _, p := range catalog()["products"].([]any) {
				if pm := p.(map[string]any); pm["id"] == id {
					return int64(pm["prices"].([]any)[0].(map[string]any)["amountCents"].(int))
				}
			}
			return 0
		}
		newMonthly, oldMonthly := monthlyOf(product["id"]), monthlyOf(sv["productId"])
		kind := "downgrade"
		if newMonthly > oldMonthly {
			kind = "upgrade"
			pay := "credit"
			if s.billing.postpaid {
				pay = "postpaid"
			}
			if e := s.charge(pay, newMonthly, 0); e != nil {
				return done(0, nil, e)
			}
		}
		sv["productId"], sv["productName"] = product["id"], product["name"]
		return done(200, map[string]any{"kind": kind, "prorationCents": 0, "effectiveAt": "2026-12-06T12:00:00.000Z",
			"prorationInvoiceId": nil, "checkoutUrl": nil, "monthlyCents": newMonthly}, nil)
	case "GET services/:id/ssh-keys":
		vm, e := vmOr404()
		if e != nil {
			return done(0, nil, e)
		}
		return done(200, map[string]any{"username": "faastic", "keys": []any{}, "publicKeys": strings.Join(vm.keys, "\n"), "passwordSsh": false}, nil)
	case "PUT services/:id/ssh-keys":
		vm, e := vmOr404()
		if e != nil {
			return done(0, nil, e)
		}
		var keys []string
		for _, k := range strings.Split(str(body, "publicKeys"), "\n") {
			if k = strings.TrimSpace(k); k != "" {
				keys = append(keys, k)
			}
		}
		if len(keys) == 0 {
			return done(0, nil, errInvalid("Add at least one SSH public key"))
		}
		vm.keys = keys
		return done(202, map[string]any{"jobId": newID(), "action": "ssh_keys"}, nil)
	case "GET services/:id/credentials":
		vm, e := vmOr404()
		if e != nil {
			return done(0, nil, e)
		}
		if vm.pwd == "" {
			return done(0, nil, errInvalid("No initial credentials on record (use your SSH key, or reset from the console)"))
		}
		return done(200, map[string]any{"username": "faastic", "password": vm.pwd, "note": "Initial password - for the console."}, nil)

	case "GET domains/:id":
		sv := s.service(seg[1])
		if sv == nil || sv["type"] != "domain" {
			return done(0, nil, errNotFound("Domain not found"))
		}
		d := s.billing.domains[str(sv, "id")]
		locked := d.locked
		sb := s.subOf(str(sv, "id"))
		return done(200, map[string]any{
			"id": sv["id"], "domain": sv["label"], "status": sv["status"], "registered": sv["status"] == "active",
			"expiresAt": d.expiresAt, "autoRenew": d.autoRenew, "hasSubscription": sb != nil, "dnsZoneId": nil,
			"usesOurNameservers": strings.HasSuffix(strings.Join(d.nameservers, ","), "faastic.net"),
			"info":               map[string]any{"status": "ACT", "expiresAt": d.expiresAt, "nameServers": d.nameservers, "locked": locked},
		}, nil)
	case "PUT domains/:id/nameservers":
		d := s.billing.domains[strings.ToLower(seg[1])]
		if d == nil {
			return done(0, nil, errNotFound("Domain not found"))
		}
		raw, _ := body["nameservers"].([]any)
		if len(raw) < 2 {
			return done(0, nil, errInvalid("body/nameservers must NOT have fewer than 2 items"))
		}
		d.nameservers = nil
		for _, n := range raw {
			d.nameservers = append(d.nameservers, strings.ToLower(fmt.Sprint(n)))
		}
		return done(200, map[string]any{"ok": true}, nil)
	case "POST domains/:id/setup-dns":
		d := s.billing.domains[strings.ToLower(seg[1])]
		if d == nil {
			return done(0, nil, errNotFound("Domain not found"))
		}
		d.nameservers = []string{"ns1.faastic.net", "ns2.faastic.net"}
		return done(200, map[string]any{"ok": true}, nil)
	case "PUT domains/:id/autorenew":
		d := s.billing.domains[strings.ToLower(seg[1])]
		if d == nil {
			return done(0, nil, errNotFound("Domain not found"))
		}
		d.autoRenew = body["on"] == true
		return done(200, map[string]any{"ok": true}, nil)
	case "PUT domains/:id/lock":
		d := s.billing.domains[strings.ToLower(seg[1])]
		if d == nil {
			return done(0, nil, errNotFound("Domain not found"))
		}
		d.locked = body["locked"] == true
		return done(200, map[string]any{"ok": true}, nil)
	case "PUT domains/:id/contacts":
		d := s.billing.domains[strings.ToLower(seg[1])]
		if d == nil {
			return done(0, nil, errNotFound("Domain not found"))
		}
		roles, _ := body["roles"].([]any)
		for _, r := range roles {
			if r == "owner" {
				return done(0, nil, &apiErr{status: 403, code: "forbidden", msg: "Changing a domain's owner needs a signed-in session, not an API token"})
			}
		}
		if s.contacts[str(body, "contactId")] == nil {
			return done(0, nil, errNotFound("Contact not found"))
		}
		out := []any{}
		for _, r := range roles {
			d.contacts[fmt.Sprint(r)] = str(body, "contactId")
			out = append(out, map[string]any{"role": r, "action": "replaced"})
		}
		return done(200, map[string]any{"results": out, "ownerChanged": false}, nil)
	}
	return 0, nil, nil, false
}

func ipv6View(vm *vmState) map[string]any {
	if !vm.ipv6 {
		return map[string]any{"available": true, "enabled": false, "subnet": nil, "address": nil, "gateway": nil, "appliedOnBoot": false}
	}
	return map[string]any{"available": true, "enabled": true, "subnet": "2001:db8:1:5::/64", "address": "2001:db8:1:5::1",
		"gateway": "2001:db8:1:5::ffff", "appliedOnBoot": true}
}
