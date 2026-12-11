package cli

import (
	"reflect"
	"strings"
	"testing"
)

func TestParsePortSpec(t *testing.T) {
	pub := func(n int) *int { return &n }
	for in, want := range map[string]portRow{
		"8080":           {port: 8080, typ: "HTTP"},
		"5432":           {port: 5432, typ: "TCP"},
		"2525/tcp:25":    {port: 2525, typ: "TCP", publish: pub(25)},
		"25:25":          {port: 25, typ: "TCP", publish: pub(25)},
		"9000/udp:31000": {port: 9000, typ: "UDP", publish: pub(31000)},
	} {
		got, err := parsePortSpec(in)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v %v", in, got, err)
		}
	}
	for _, bad := range []string{"8080:31000", "2525/tcp:0", "2525/tcp:x", "2525/sctp:25", "0"} {
		if _, err := parsePortSpec(bad); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

func TestServiceAddPublishedPort(t *testing.T) {
	f, cfg := setup(t)
	f.approved = []int{25}
	r := zenavo(t, cfg, "", nil, "-p", "proj_shop", "service", "add", "mail", "--image", "ghcr.io/acme/mail:1", "--port", "2525/tcp:25", "--port", "8080")
	if r.code != 0 {
		t.Fatalf("%+v", r)
	}
	ports := added(t, f)["ports"].([]any)
	if p := ports[0].(map[string]any); p["port"] != float64(2525) || p["type"] != "TCP" || p["publish"] != float64(25) {
		t.Fatalf("ports %v", ports)
	}
	if p := ports[1].(map[string]any); p["publish"] != nil {
		t.Fatalf("ports %v", ports)
	}
}

func TestServicePublish(t *testing.T) {
	f, cfg := setup(t)
	port := func(i int) map[string]any {
		f.mu.Lock()
		defer f.mu.Unlock()
		ports := f.manifest["services"].([]any)[1].(map[string]any)["ports"].([]any)
		if i >= len(ports) {
			return nil
		}
		return ports[i].(map[string]any)
	}
	// A port the service lacks is added and published.
	if r := zenavo(t, cfg, "", nil, "-p", "shop", "-s", "db", "service", "publish", "5432:31432"); r.code != 0 {
		t.Fatalf("%+v", r)
	}
	if p := port(0); p["port"] != float64(5432) || p["type"] != "TCP" || p["publish"] != float64(31432) || p["id"] != "main" {
		t.Fatalf("port %v", p)
	}
	// A special port the team is not approved for: the API's answer, which says how to ask, reaches the user.
	r := zenavo(t, cfg, "", nil, "-p", "shop", "-s", "db", "service", "publish", "5432/tcp:25")
	if r.code == 0 || !strings.Contains(r.stderr, "needs approval") {
		t.Fatalf("%+v", r)
	}
	f.mu.Lock()
	f.approved = []int{25}
	f.mu.Unlock()
	if r := zenavo(t, cfg, "", nil, "-p", "shop", "-s", "db", "service", "publish", "5432/tcp:25"); r.code != 0 {
		t.Fatalf("%+v", r)
	}
	if p := port(0); p["publish"] != float64(25) || port(1) != nil {
		t.Fatalf("port %v", p)
	}
	if r := zenavo(t, cfg, "", nil, "-p", "shop", "-s", "db", "service", "publish", "5432", "--private"); r.code != 0 {
		t.Fatalf("%+v", r)
	}
	if p := port(0); p["publish"] != nil {
		t.Fatalf("port %v", p)
	}
	// HTTP ports get domains, and a public port or --private is needed.
	for _, args := range [][]string{{"-s", "web", "service", "publish", "8080/tcp:31080"}, {"-s", "db", "service", "publish", "5432"}, {"-s", "db", "service", "publish", "6000:31000"}} {
		if r := zenavo(t, cfg, "", nil, append([]string{"-p", "shop"}, args...)...); r.code == 0 {
			t.Errorf("%v accepted", args)
		}
	}
}

func TestTeamSpecialPorts(t *testing.T) {
	f, cfg := setup(t)
	if r := zenavo(t, cfg, "", nil, "team", "special-ports", "request", "25"); r.code != 2 {
		t.Fatalf("a request needs a reason: %+v", r)
	}
	if r := zenavo(t, cfg, "", nil, "team", "special-ports", "request", "31000", "--reason", "x"); r.code != 2 {
		t.Fatalf("NodePort range needs no approval: %+v", r)
	}
	r := zenavo(t, cfg, "", nil, "team", "special-ports", "request", "25", "587", "--reason", "Inbound mail")
	if r.code != 0 || !strings.Contains(r.stdout, "25, 587") || !strings.Contains(r.stdout, "pending") {
		t.Fatalf("%+v", r)
	}
	if body := f.bodies["POST /api/teams/team_me/special-ports"]; body["reason"] != "Inbound mail" || len(body["ports"].([]any)) != 2 {
		t.Fatal(body)
	}
	f.mu.Lock()
	f.approved = []int{25}
	f.mu.Unlock()
	if r := zenavo(t, cfg, "", nil, "team", "special-ports", "ls"); r.code != 0 || !strings.Contains(r.stdout, "Approved special ports: 25") {
		t.Fatalf("%+v", r)
	}
}
