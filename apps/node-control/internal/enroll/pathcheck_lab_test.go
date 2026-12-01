package enroll

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/valentinalexeev/headlamp/apps/node-control/internal/core"
)

// labCritical are the classes of the lab faults that cut a bridge off. Written out here, not read from
// pathCritical, so that a change there shows in this test.
var labCritical = map[string]bool{"ip-blocked": true, "sni-blocked": true, "dns-tampered": true}

// TestPathcheckLab reads the GET /v1/pathcheck answers that the lab test tests/e2e/pathcheck recorded from a real
// ingress-agent under network faults (<class>.<run>.json, runs 1 and 2 of a streak). It serves each through a
// stub agent, reads it with the agent client, and checks the overview: no item after one bad run, and after two an
// item with the class, critical for the classes that cut a bridge off. Without PATHCHECK_LAB_DIR it is skipped.
func TestPathcheckLab(t *testing.T) {
	dir := os.Getenv("PATHCHECK_LAB_DIR")
	if dir == "" {
		t.Skip("PATHCHECK_LAB_DIR is set by tests/e2e/pathcheck")
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no answers in PATHCHECK_LAB_DIR: %v", err)
	}
	const tok = "lab-token"
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".json")
		class, run, _ := strings.Cut(name, ".")
		t.Run(name, func(t *testing.T) {
			body, err := os.ReadFile(file) //nolint:gosec // a file of the lab test
			if err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/pathcheck" || r.Header.Get("Authorization") != "Bearer "+tok {
					http.NotFound(w, r)
					return
				}
				_, _ = w.Write(body)
			}))
			defer srv.Close()
			f := newRegFx(t, func(rc *RegistryConfig) {
				rc.Agents = map[string]Agent{"ingress-1": NewAgent(srv.URL, tok, nil)}
			})
			items, lines, err := attentionFor(f).Attention(context.Background(), "alice@")
			if err != nil {
				t.Fatal(err)
			}
			var line *core.SystemLine
			for i := range lines {
				if lines[i].Name == "Bridge paths" {
					line = &lines[i]
				}
			}
			if line == nil {
				t.Fatalf("no Bridge paths line: %+v", lines)
			}
			it := itemWithID(items, "bridge-path-ingress-1")
			t.Logf("line %s: %s; item %+v", line.State, line.Summary, it)
			switch {
			case class == pathClassOK || run == "1":
				if it != nil {
					t.Fatalf("an item for %s, run %s: %+v", class, run, it)
				}
				if class == pathClassOK && line.State != "ok" {
					t.Fatalf("ok line: %+v", line)
				}
			case it == nil || !strings.Contains(it.Title, class):
				t.Fatalf("no item for %s after two runs: %+v", class, it)
			case labCritical[class] && (it.Level != core.LevelCritical || line.State != "critical"):
				t.Fatalf("%s must be critical: %+v %+v", class, it, line)
			case !labCritical[class] && (it.Level != core.LevelInfo || line.State != "ok"):
				t.Fatalf("%s must be info: %+v %+v", class, it, line)
			}
		})
	}
}
