package cli

import (
	"reflect"
	"strings"
	"testing"
)

func TestWithTag(t *testing.T) {
	for in, want := range map[string]string{
		"ghcr.io/mailsail-app/mailsail:0.0.1":  "ghcr.io/mailsail-app/mailsail:0.0.2",
		"postgres":                             "postgres:0.0.2",
		"registry:5000/acme/app":               "registry:5000/acme/app:0.0.2",
		"registry:5000/acme/app:1@sha256:abcd": "registry:5000/acme/app:0.0.2",
	} {
		if got := withTag(in, "0.0.2"); got != want {
			t.Errorf("withTag(%s) = %s, want %s", in, got, want)
		}
	}
}

func TestServiceSource(t *testing.T) {
	f, cfg := setup(t)
	source := func(i int) map[string]any {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.manifest["x_unknown"] != "keep me" {
			t.Errorf("unknown field lost: %v", f.manifest)
		}
		return f.manifest["services"].([]any)[i].(map[string]any)["source"].(map[string]any)
	}

	// No flags: shows the source and saves nothing.
	r := zenavo(t, cfg, "", nil, "-p", "shop", "-s", "db", "service", "source")
	if r.code != 0 || strings.TrimSpace(r.stdout) != "postgres:16" || called(f, "PUT ") {
		t.Fatalf("%+v", r)
	}

	// --tag keeps the repository; without --deploy nothing deploys.
	if r := zenavo(t, cfg, "", nil, "-p", "shop", "-s", "db", "service", "source", "--tag", "17"); r.code != 0 || !strings.Contains(r.stderr, "postgres:16 → postgres:17") {
		t.Fatalf("%+v", r)
	}
	if got := source(1); !reflect.DeepEqual(got, map[string]any{"image": "postgres:17"}) {
		t.Fatalf("source %v", got)
	}
	if called(f, "POST /api/projects/proj_shop/services/db/deploy") {
		t.Fatal("deployed without --deploy")
	}

	// --image with --deploy saves, then deploys that service.
	if r := zenavo(t, cfg, "", nil, "-p", "shop", "-s", "db", "service", "source", "--image", "ghcr.io/acme/pg:2", "--deploy"); r.code != 0 {
		t.Fatalf("%+v", r)
	}
	if got := source(1)["image"]; got != "ghcr.io/acme/pg:2" || !called(f, "POST /api/projects/proj_shop/services/db/deploy") {
		t.Fatalf("image %v, calls %v", got, f.calls)
	}

	// --branch on a Git service changes only the ref.
	if r := zenavo(t, cfg, "", nil, "-p", "shop", "-s", "web", "service", "source", "--branch", "release"); r.code != 0 {
		t.Fatalf("%+v", r)
	}
	if got := source(0); got["git"] != "https://github.com/a/shop" || got["ref"] != "release" {
		t.Fatalf("source %v", got)
	}

	// --git without --branch takes the repository's default branch.
	if r := zenavo(t, cfg, "", nil, "-p", "shop", "-s", "web", "service", "source", "--git", "acme/api"); r.code != 0 {
		t.Fatalf("%+v", r)
	}
	if got := source(0); got["git"] != "https://github.com/acme/api" || got["ref"] != "trunk" {
		t.Fatalf("source %v", got)
	}

	// Git → image drops the Git-only settings.
	f.mu.Lock()
	f.manifest["services"].([]any)[0].(map[string]any)["source"].(map[string]any)["build_args"] = map[string]any{"A": "1"}
	f.manifest["services"].([]any)[0].(map[string]any)["source"].(map[string]any)["target"] = "web"
	f.mu.Unlock()
	if r := zenavo(t, cfg, "", nil, "-p", "shop", "-s", "web", "service", "source", "--image", "nginx:alpine"); r.code != 0 {
		t.Fatalf("%+v", r)
	}
	if got := source(0); got["image"] != "nginx:alpine" || got["git"] != nil || got["build_args"] != nil || got["target"] != nil {
		t.Fatalf("source %v", got)
	}
}

func TestServiceSourceRejects(t *testing.T) {
	_, cfg := setup(t)
	for _, c := range []struct {
		svc  string
		args []string
		want string
	}{
		{"db", []string{"--image", "a", "--tag", "1"}, "give one of"},
		{"db", []string{"--image", "a", "--branch", "main"}, "--branch applies to Git"},
		{"db", []string{"--tag", "ghcr.io/a:1"}, "only the tag"},
		{"db", []string{"--deploy"}, "nothing to change"},
		{"db", []string{"--branch", "main"}, "not built from Git"},
		{"web", []string{"--tag", "2"}, "not built from an image"},
	} {
		r := zenavo(t, cfg, "", nil, append([]string{"-p", "shop", "-s", c.svc, "service", "source"}, c.args...)...)
		if r.code == 0 || !strings.Contains(r.stderr, c.want) {
			t.Errorf("%v: %+v", c.args, r)
		}
	}
}
