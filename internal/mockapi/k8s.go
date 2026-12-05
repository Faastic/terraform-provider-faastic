// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package mockapi

import (
	"encoding/base64"
	"fmt"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
)

// Managed Kubernetes as platform PR #110 serves it, ordered through the
// cart (platform PR #128).

const (
	ProductK8sID = "0b6c1a2e-0000-4000-8000-0000000000d7"
	K8sCAPem     = "-----BEGIN CERTIFICATE-----\nMIIBmock\n-----END CERTIFICATE-----\n"
)

var k8sVersions = []string{"1.34.1", "1.33.4"} // newest first; 1.33.4 is the default

type k8sCluster struct {
	name, state, version, hostname, networkID, apiMode, ipv4 string
	nodeCount, lbLimit, volumeGb                             int64
	ingress, certManager, autoUpgrade                        bool
	day, hour                                                int64
	rules                                                    []any
	appBackups                                               map[string]any
	task                                                     string
	taskReads                                                int
	regTokens                                                []map[string]any
	kubeconfigs                                              map[string]bool
}

var k8sNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 _.-]{0,39}$`)

func k8sProduct() map[string]any {
	return map[string]any{"id": ProductK8sID, "slug": "k8s-s", "type": "kubernetes", "name": "Kubernetes S",
		"spec":         map[string]any{"nodeVcpu": 2, "nodeRamMb": 4096, "nodeDiskGb": 80, "includedNodes": 3, "maxNodes": 10, "registryGb": 20},
		"availability": map[string]any{"available": true, "unlimited": true},
		"prices":       []any{map[string]any{"period": "monthly", "amountCents": 6000, "setupFeeCents": 0, "currency": "EUR"}}}
}

// startTask puts the cluster in "updating" until the next read or two.
func (c *k8sCluster) startTask(summary string) {
	c.task, c.taskReads, c.state = summary, 1, "updating"
}

func (s *Server) k8sView(id string) map[string]any {
	c := s.k8s[id]
	if c.task != "" {
		if c.taskReads > 0 {
			c.taskReads--
		} else {
			c.task, c.state = "", "running"
		}
	}
	var task any
	if c.task != "" {
		task = map[string]any{"id": "t-" + id[:4], "kind": "update", "summary": c.task, "status": "running"}
	}
	up := []any{}
	for _, v := range k8sVersions {
		if versionGreater(v, c.version) {
			up = append(up, v)
		}
	}
	reg := map[string]any{"internalName": "registry." + id[:8] + ".svc", "publicName": nil}
	endpoint := "https://" + c.ipv4 + ":6443"
	if c.hostname != "" {
		reg["publicName"] = "registry." + c.hostname
		endpoint = "https://" + c.hostname + ":6443"
	}
	nodes := []any{map[string]any{"name": "cp-1", "role": "control_plane", "state": "running", "address": "10.0.0.2", "version": c.version, "ready": true}}
	for i := int64(1); i <= c.nodeCount; i++ {
		nodes = append(nodes, map[string]any{"name": fmt.Sprintf("node-%d", i), "role": "node", "state": "running",
			"address": fmt.Sprintf("10.0.0.%d", 10+i), "version": c.version, "ready": true})
	}
	return map[string]any{
		"id": id, "name": c.name, "slug": strings.ToLower(strings.ReplaceAll(c.name, " ", "-")), "serviceStatus": str(s.service(id), "status"),
		"state": c.state, "stateDetail": nil, "version": c.version, "targetVersion": nil, "upgradesAvailable": up,
		"hostname": nilIfEmpty(c.hostname), "endpoint": endpoint, "publicIpv4": c.ipv4, "publicIpv6": nil,
		"privateNetwork": map[string]any{"id": c.networkID, "name": "k8s-" + c.name, "cidr": "10.0.0.0/24"},
		"apiAccess":      c.apiMode, "nodeCount": c.nodeCount,
		"plan":  map[string]any{"productId": ProductK8sID, "name": "Kubernetes S", "includedNodes": 3, "maxNodes": 10},
		"nodes": nodes, "registry": reg,
		"addons":      map[string]any{"ingress": c.ingress, "certManager": c.certManager},
		"maintenance": map[string]any{"dayOfWeek": c.day, "hour": c.hour},
		"autoUpgrade": c.autoUpgrade,
		"caps":        map[string]any{"maxNodes": nil, "maxVolumeGb": c.volumeGb, "extraLoadBalancers": c.lbLimit},
		"apiCaPem":    K8sCAPem, "task": task,
	}
}

// versionGreater compares dotted versions numerically.
func versionGreater(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		var x, y int
		x, _ = strconv.Atoi(pa[i])
		y, _ = strconv.Atoi(pb[i])
		if x != y {
			return x > y
		}
	}
	return len(pa) > len(pb)
}

func (s *Server) newK8sCluster(id string, in map[string]any) {
	version := firstOf(str(in, "version"), "1.33.4")
	nodes := int64(3)
	if n, ok := in["nodeCount"].(float64); ok {
		nodes = int64(n)
	}
	addons, _ := in["addons"].(map[string]any)
	flag := func(k string) bool {
		if v, ok := addons[k].(bool); ok {
			return v
		}
		return true
	}
	net := str(in, "networkId")
	if net == "" {
		net = newID()
	}
	rules, _ := in["apiRules"].([]any)
	if rules == nil {
		rules = []any{}
	}
	s.k8s[id] = &k8sCluster{
		name: str(in, "name"), state: "creating", version: version, hostname: str(in, "hostname"), networkID: net,
		apiMode: firstOf(str(in, "apiAccess"), "anywhere"), ipv4: fmt.Sprintf("203.0.113.%d", 100+len(s.k8s)),
		nodeCount: nodes, lbLimit: 2, volumeGb: 100, ingress: flag("ingress"), certManager: flag("certManager"),
		day: 0, hour: 3, rules: rules, task: "Creating the cluster", taskReads: 2, kubeconfigs: map[string]bool{},
	}
}

// K8sCluster reports a cluster's version, node count and state (for tests).
func (s *Server) K8sCluster(id string) (version string, nodes int64, state string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.k8s[id]
	if c == nil {
		return "", 0, "", false
	}
	return c.version, c.nodeCount, c.state, true
}

// K8sKubeconfigs counts a cluster's live kubeconfigs (for tests).
func (s *Server) K8sKubeconfigs(id string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.k8s[id]; c != nil {
		return len(c.kubeconfigs)
	}
	return 0
}

// routeK8s serves /kubernetes, /cart/checkout and /services/{id}/kubernetes.
func (s *Server) routeK8s(tmpl string, seg []string, body map[string]any) (int, any, *apiErr, bool) {
	done := func(st int, out any, e *apiErr) (int, any, *apiErr, bool) { return st, out, e, true }
	switch tmpl {
	case "GET kubernetes/options":
		return done(200, map[string]any{
			"plans": []any{map[string]any{"id": ProductK8sID, "name": "Kubernetes S", "description": "3 nodes",
				"spec": k8sProduct()["spec"], "prices": k8sProduct()["prices"]}},
			"versions": []any{map[string]any{"version": "1.34.1", "minor": "1.34", "state": "available"},
				map[string]any{"version": "1.33.4", "minor": "1.33", "state": "default"}},
			"zones": []any{map[string]any{"id": ZoneID, "name": "Ghent 1", "slug": "be-ghe-1"}}, "networks": []any{}, "dnsZones": []any{},
		}, nil)
	case "GET kubernetes":
		out := []any{}
		for _, sv := range s.services {
			if id := str(sv, "id"); s.k8s[id] != nil && sv["status"] != "terminated" {
				out = append(out, s.k8sView(id))
			}
		}
		return done(200, out, nil)
	case "POST cart/checkout":
		return done(s.cartCheckout(body))
	}
	if len(seg) < 3 || seg[0] != "services" || seg[2] != "kubernetes" {
		return 0, nil, nil, false
	}
	id := seg[1]
	sv, c := s.service(id), s.k8s[id]
	if sv == nil || c == nil {
		return done(0, nil, errNotFound("Cluster not found"))
	}
	if sv["status"] == "terminated" || sv["status"] == "terminating" {
		return done(0, nil, errInvalid("This cluster has been deleted"))
	}
	if sv["status"] == "pending" {
		return done(0, nil, errConflict("This cluster hasn't been created yet"))
	}
	busy := func() *apiErr {
		if c.task != "" && c.taskReads > 0 {
			return errConflict("The cluster is busy (" + c.task + ") - try again when it's done")
		}
		return nil
	}
	switch tmpl {
	case "GET services/:id/kubernetes":
		return done(200, s.k8sView(id), nil)
	case "PATCH services/:id/kubernetes":
		if v, ok := body["autoUpgrade"].(bool); ok {
			c.autoUpgrade = v
		}
		if m, ok := body["maintenance"].(map[string]any); ok {
			c.day, c.hour = int64(m["dayOfWeek"].(float64)), int64(m["hour"].(float64))
		}
		if a, ok := body["addons"].(map[string]any); ok {
			if e := busy(); e != nil {
				return done(0, nil, e)
			}
			if v, ok := a["ingress"].(bool); ok {
				c.ingress = v
			}
			if v, ok := a["certManager"].(bool); ok {
				c.certManager = v
			}
			c.startTask("Changing add-ons")
		}
		return done(200, s.k8sView(id), nil)
	case "PUT services/:id/kubernetes/hostname":
		if e := busy(); e != nil {
			return done(0, nil, e)
		}
		c.hostname = str(body, "hostname")
		c.startTask("Changing the hostname")
		return done(200, s.k8sView(id), nil)
	case "PUT services/:id/kubernetes/nodes":
		if e := busy(); e != nil {
			return done(0, nil, e)
		}
		n, _ := body["count"].(float64)
		if n < 3 || n > 10 {
			return done(0, nil, errInvalid("This plan runs 3 to 10 nodes"))
		}
		c.nodeCount = int64(n)
		c.startTask("Scaling")
		return done(200, s.k8sView(id), nil)
	case "POST services/:id/kubernetes/upgrade":
		if e := busy(); e != nil {
			return done(0, nil, e)
		}
		v := str(body, "version")
		if !versionGreater(v, c.version) || (v != k8sVersions[0] && v != k8sVersions[1]) {
			return done(0, nil, errInvalid("Kubernetes "+v+" isn't an upgrade this cluster can take"))
		}
		c.version = v
		c.startTask("Upgrading to " + v)
		return done(200, s.k8sView(id), nil)
	case "GET services/:id/kubernetes/api-access":
		return done(200, map[string]any{"mode": c.apiMode, "rules": c.rules}, nil)
	case "PUT services/:id/kubernetes/api-access":
		mode := str(body, "mode")
		rules, _ := body["rules"].([]any)
		if mode == "list" && len(rules) == 0 {
			return done(0, nil, errInvalid("Add at least one range, or allow access from anywhere"))
		}
		for _, r := range rules {
			if _, err := netip.ParsePrefix(str(r.(map[string]any), "cidr")); err != nil {
				return done(0, nil, errInvalid("Not a valid range"))
			}
		}
		if rules == nil {
			rules = []any{}
		}
		c.apiMode, c.rules = mode, rules
		return done(200, map[string]any{"mode": c.apiMode, "rules": c.rules}, nil)
	case "GET services/:id/kubernetes/volumes":
		return done(200, map[string]any{"usedGb": 0, "volumeGb": 0, "snapshotGb": 0, "maxGb": c.volumeGb, "volumes": []any{}, "snapshots": []any{}}, nil)
	case "PUT services/:id/kubernetes/volume-limit":
		gb, _ := body["gb"].(float64)
		c.volumeGb = int64(gb)
		return done(200, map[string]any{"maxGb": c.volumeGb}, nil)
	case "PUT services/:id/kubernetes/load-balancer-limit":
		n, _ := body["count"].(float64)
		c.lbLimit = int64(n)
		return done(200, map[string]any{"count": c.lbLimit}, nil)
	case "GET services/:id/kubernetes/backups":
		apps := map[string]any{"configured": false, "enabled": false, "s3": nil, "schedule": nil, "volumes": true}
		if b := c.appBackups; b != nil {
			apps = b
		}
		return done(200, map[string]any{"apps": apps}, nil)
	case "PUT services/:id/kubernetes/backups/apps":
		if body["enabled"] != true {
			if c.appBackups != nil {
				c.appBackups["enabled"] = false
			}
			return done(200, map[string]any{}, nil)
		}
		s3, _ := body["s3"].(map[string]any)
		if s3 == nil || str(s3, "bucket") == "" {
			return done(0, nil, errInvalid("Tell us which S3 bucket the backups go to"))
		}
		if str(s3, "secretAccessKey") == "" {
			return done(0, nil, errInvalid("Enter the secret key: the backups would go to another bucket or account"))
		}
		vol := true
		if v, ok := body["volumes"].(bool); ok {
			vol = v
		}
		c.appBackups = map[string]any{"configured": true, "enabled": true, "volumes": vol, "schedule": body["schedule"],
			"s3": map[string]any{"endpoint": str(s3, "endpoint"), "region": firstOf(str(s3, "region"), "us-east-1"), "bucket": str(s3, "bucket"),
				"prefix": str(s3, "prefix"), "accessKeyId": str(s3, "accessKeyId"), "hasSecret": true}}
		return done(200, map[string]any{}, nil)
	case "GET services/:id/kubernetes/registry/tokens":
		out := []any{}
		for _, t := range c.regTokens {
			out = append(out, t)
		}
		return done(200, out, nil)
	case "POST services/:id/kubernetes/registry/tokens":
		if str(body, "scope") == "push" {
			return done(0, nil, &apiErr{status: 403, code: "forbidden", msg: "Push tokens are created in the portal"})
		}
		tid := newID()
		exp := any(nil)
		if d, ok := body["days"].(float64); ok {
			exp = fmt.Sprintf("2027-01-%02dT00:00:00.000Z", 1+int(d)%28)
		}
		t := map[string]any{"id": tid, "name": str(body, "name"), "username": "tok-" + tid[:8], "scope": firstOf(str(body, "scope"), "pull"),
			"expiresAt": exp, "createdAt": "2026-12-06T10:00:00.000Z", "revoked": false}
		c.regTokens = append(c.regTokens, t)
		out := map[string]any{"password": "reg-secret-" + tid[:8]}
		for k, v := range t {
			out[k] = v
		}
		return done(201, out, nil)
	case "DELETE services/:id/kubernetes/registry/tokens/:id":
		for i, t := range c.regTokens {
			if t["id"] == seg[5] {
				c.regTokens = append(c.regTokens[:i], c.regTokens[i+1:]...)
				return done(204, nil, nil)
			}
		}
		return done(0, nil, errNotFound("Token not found"))
	case "POST services/:id/kubernetes/kubeconfigs":
		h, _ := body["hours"].(float64)
		if _, ok := body["days"]; ok || h < 1 || h > 24 {
			return done(0, nil, errInvalid("Through an API token a kubeconfig lasts 1-24 hours"))
		}
		kid := newID()
		c.kubeconfigs[kid] = true
		server := s.k8sView(id)["endpoint"].(string)
		kc := "apiVersion: v1\nkind: Config\nclusters:\n- name: " + c.name + "\n  cluster:\n    server: " + server +
			"\n    certificate-authority-data: " + base64.StdEncoding.EncodeToString([]byte(K8sCAPem)) +
			"\nusers:\n- name: terraform\n  user:\n    token: kc-token-" + kid[:8] + "\n"
		return done(201, map[string]any{"id": kid, "name": str(body, "name"), "role": str(body, "role"),
			"expiresAt": "2026-12-06T11:00:00.000Z", "kubeconfig": kc}, nil)
	case "DELETE services/:id/kubernetes/kubeconfigs/:id":
		if !c.kubeconfigs[seg[4]] {
			return done(0, nil, errNotFound("Kubeconfig not found"))
		}
		delete(c.kubeconfigs, seg[4])
		return done(204, nil, nil)
	}
	return done(0, nil, errNotFound("Route not found"))
}

// cartCheckout orders the cart's service items on credit or post-pay.
func (s *Server) cartCheckout(body map[string]any) (int, any, *apiErr) {
	if body["acceptTerms"] != true {
		return 0, nil, errInvalid("Accept the Terms of Service (acceptTerms: true) to order")
	}
	if p := str(body, "payWith"); p != "credit" && p != "postpaid" {
		return 0, nil, errInvalid("body/payWith must be equal to one of the allowed values")
	}
	items, _ := body["items"].([]any)
	if len(items) == 0 {
		return 0, nil, errInvalid("The cart is empty")
	}
	project := firstOf(str(body, "projectId"), DefaultProjectID)
	if s.projects[project] == nil {
		return 0, nil, errNotFound("Project not found")
	}
	var monthly int64
	for _, it := range items {
		m := it.(map[string]any)
		if str(m, "productId") != ProductK8sID && str(m, "productSlug") != "k8s-s" {
			return 0, nil, errNotFound("Product not found")
		}
		k, _ := m["kubernetes"].(map[string]any)
		if k == nil || !k8sNameRe.MatchString(str(k, "name")) {
			return 0, nil, errInvalid("A Kubernetes item needs a name")
		}
		if n := str(k, "networkId"); n != "" && s.networks[n] == nil {
			return 0, nil, errNotFound("Network not found")
		}
		monthly += 6000
	}
	if e := s.charge(str(body, "payWith"), monthly, 0); e != nil {
		return 0, nil, e
	}
	out := []any{}
	for _, it := range items {
		m := it.(map[string]any)
		k := m["kubernetes"].(map[string]any)
		sv := s.newService("kubernetes", firstOf(str(m, "label"), str(k, "name")), project, ProductK8sID, "Kubernetes S", str(body, "payWith"))
		s.newK8sCluster(str(sv, "id"), k)
		out = append(out, map[string]any{"id": sv["id"], "type": "kubernetes", "status": "pending"})
	}
	return 201, map[string]any{"services": out, "invoice": nil, "checkoutUrl": nil,
		"credit": map[string]any{"chargedMicros": 0, "balanceMicros": s.billing.balanceMicros}}, nil
}
