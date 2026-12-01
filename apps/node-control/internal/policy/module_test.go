package policy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/valentinalexeev/headlamp/apps/node-control/internal/authz"
	"github.com/valentinalexeev/headlamp/apps/node-control/internal/core"
	"github.com/valentinalexeev/headlamp/apps/node-control/internal/headscale"
	"github.com/valentinalexeev/headlamp/apps/node-control/internal/ui"
)

const (
	adminAddr  = "100.64.0.1:5555"
	otherAddr  = "100.64.0.2:5555"
	taggedAddr = "100.64.0.3:5555"
	errAddr    = "100.64.0.4:5555"
)

const wantCSP = ui.PageCSP

func fakeTailnet() *authz.FakeTailnet {
	return authz.NewFakeTailnet(map[string]authz.Who{
		"100.64.0.1": {Login: "alice@"},
		"100.64.0.2": {Login: "bob@"},
		"100.64.0.3": {Login: "alice@", Tags: []string{"tag:server"}},
		"100.64.0.4": {Err: errors.New("whois down")},
	})
}

func baseEnv(t *testing.T) map[string]string {
	return map[string]string{
		"POLICY_DB":              filepath.Join(t.TempDir(), "policy.db"),
		"POLICY_ADMIN_USERS":     "alice",
		"ENROLL_ALLOWED_HOSTS":   "node-control.example.com,*.example.net",
		"HEADSCALE_LOGIN_SERVER": "https://hs.example.com",
		"HEADSCALE_API_KEY":      "secret-key-value",
	}
}

type harness struct {
	mux *core.Mux
	mod core.Module
	api *fakeAPI
}

func register(t *testing.T, env map[string]string, api API, log *slog.Logger) (*core.Mux, core.Module, error) {
	t.Helper()
	mux := core.NewMux()
	if log == nil {
		log = slog.Default()
	}
	m := New(core.MapEnv(env), api)
	err := m.Register(&core.Routes{Admin: mux, Env: core.MapEnv(env), Tailnet: fakeTailnet(), Log: log})
	return mux, m, err
}

func newHarness(t *testing.T, env map[string]string) *harness {
	t.Helper()
	api := newFakeAPI(`{"acls":[]}`)
	mux, m, err := register(t, env, api, nil)
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	t.Cleanup(func() { m.(core.Stopper).Stop(context.Background()) })
	return &harness{mux: mux, mod: m, api: api}
}

func (h *harness) do(method, path, addr, body string, json bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr = addr
	if json {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.mux.ServeHTTP(rec, req)
	return rec
}

func (h *harness) post(path, body string) *httptest.ResponseRecorder {
	return h.do("POST", path, adminAddr, body, true)
}

func (h *harness) confirm(t *testing.T) *httptest.ResponseRecorder {
	t.Helper()
	p, _ := h.state(t)["pending"].(map[string]any)
	id, _ := p["id"].(float64)
	return h.post("/policy/confirm", `{"change_id":`+itoa(int64(id))+`}`)
}

func (h *harness) state(t *testing.T) map[string]any {
	t.Helper()
	rec := h.do("GET", "/policy/state", adminAddr, "", false)
	if rec.Code != 200 {
		t.Fatalf("state: %d %s", rec.Code, rec.Body)
	}
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func jsonBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("body %q: %v", rec.Body, err)
	}
	return m
}

func applyBody(policy, base string) string {
	b, _ := json.Marshal(map[string]string{"policy": policy, "base_updated_at": base})
	return string(b)
}

func (h *harness) apply(t *testing.T, policy string) *httptest.ResponseRecorder {
	t.Helper()
	return h.post("/policy/apply", applyBody(policy, h.state(t)["updated_at"].(string)))
}

var allRoutes = []struct{ method, path string }{
	{"GET", "/policy"},
	{"GET", "/policy/static/policy.js"},
	{"GET", "/policy/map"},
	{"GET", "/policy/static/map.js"},
	{"GET", "/policy/static/map.css"},
	{"GET", "/policy/static/vendor/cytoscape.min.js"},
	{"GET", "/policy/state"},
	{"GET", "/policy/api/map"},
	{"POST", "/policy/api/map/preview"},
	{"POST", "/policy/preview"},
	{"POST", "/policy/apply"},
	{"POST", "/policy/confirm"},
	{"POST", "/policy/revert/1"},
	{"POST", "/policy/revert-now"},
}

func TestDisabledWithoutPolicyDB(t *testing.T) {
	env := baseEnv(t)
	delete(env, "POLICY_DB")
	mux, m, err := register(t, env, newFakeAPI("x"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := m.(core.Stopper).Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	h := &harness{mux: mux}
	for _, r := range allRoutes {
		if rec := h.do(r.method, r.path, adminAddr, "", true); rec.Code != 404 {
			t.Errorf("%s %s: %d, want 404", r.method, r.path, rec.Code)
		}
	}
}

func TestMissingAdminUsersStopsStartup(t *testing.T) {
	for _, v := range []string{"", " , ,"} {
		env := baseEnv(t)
		env["POLICY_ADMIN_USERS"] = v
		_, _, err := register(t, env, newFakeAPI("x"), nil)
		if err == nil || !strings.Contains(err.Error(), "POLICY_ADMIN_USERS") {
			t.Errorf("%q: err = %v", v, err)
		}
	}
}

func TestMissingHeadscaleSettingsStopsStartup(t *testing.T) {
	for _, k := range []string{"HEADSCALE_LOGIN_SERVER", "HEADSCALE_API_KEY"} {
		env := baseEnv(t)
		delete(env, k)
		_, _, err := register(t, env, newFakeAPI("x"), nil)
		if err == nil || !strings.Contains(err.Error(), k) {
			t.Errorf("%s: err = %v", k, err)
		}
		if err != nil && strings.Contains(err.Error(), "secret-key-value") {
			t.Errorf("%s: error leaks the key", k)
		}
	}
}

func TestBadNumericEnvStopsStartup(t *testing.T) {
	cases := map[string][]string{
		"POLICY_REVERT_SECONDS": {"abc", "29", "901", "-5"},
		"POLICY_MAX_BYTES":      {"abc", "1023", "4194305"},
	}
	for k, vals := range cases {
		for _, v := range vals {
			env := baseEnv(t)
			env[k] = v
			_, _, err := register(t, env, newFakeAPI("x"), nil)
			if err == nil || !strings.Contains(err.Error(), k) {
				t.Errorf("%s=%s: err = %v", k, v, err)
			}
		}
	}
	env := baseEnv(t)
	env["POLICY_REVERT_SECONDS"], env["POLICY_MAX_BYTES"] = "30", "1024"
	if _, _, err := register(t, env, newFakeAPI("x"), nil); err != nil {
		t.Errorf("lower bounds should be accepted: %v", err)
	}
}

func TestEveryRoute403ForNonAdminTaggedAndWhoIsError(t *testing.T) {
	h := newHarness(t, baseEnv(t))
	for _, addr := range []string{otherAddr, taggedAddr, errAddr, "garbage"} {
		for _, r := range allRoutes {
			rec := h.do(r.method, r.path, addr, "", true)
			if rec.Code != 403 || rec.Body.Len() != 0 {
				t.Errorf("%s %s from %s: %d %q", r.method, r.path, addr, rec.Code, rec.Body)
			}
		}
	}
	if h.api.calls() != 0 {
		t.Errorf("headscale called %d times for refused requests", h.api.calls())
	}
}

func TestPostRequiresJSON(t *testing.T) {
	h := newHarness(t, baseEnv(t))
	for _, p := range []string{"/policy/preview", "/policy/api/map/preview", "/policy/apply", "/policy/confirm", "/policy/revert/1", "/policy/revert-now"} {
		rec := h.do("POST", p, adminAddr, "policy=x", false)
		if rec.Code != 422 {
			t.Errorf("%s: %d", p, rec.Code)
		}
	}
	if h.api.setCount() != 0 {
		t.Error("a change was sent")
	}
}

func TestApplyConfirmFlowOverHTTP(t *testing.T) {
	h := newHarness(t, baseEnv(t))
	rec := h.apply(t, `{"acls":[1]}`)
	if rec.Code != 200 {
		t.Fatalf("apply: %d %s", rec.Code, rec.Body)
	}
	b := jsonBody(t, rec)
	if b["change_id"] == nil {
		t.Errorf("no change_id: %v", b)
	}
	if _, err := time.Parse(time.RFC3339, b["deadline"].(string)); err != nil {
		t.Errorf("deadline: %v", err)
	}
	if h.api.current() != `{"acls":[1]}` {
		t.Errorf("headscale has %q", h.api.current())
	}
	if h.state(t)["pending"] == nil {
		t.Error("expected a pending change")
	}
	if rec := h.confirm(t); rec.Code != 204 {
		t.Fatalf("confirm: %d %s", rec.Code, rec.Body)
	}
	st := h.state(t)
	if st["pending"] != nil {
		t.Error("still pending after confirm")
	}
	if st["policy"] != `{"acls":[1]}` {
		t.Errorf("policy %v", st["policy"])
	}
}

func TestPreviewOverHTTP(t *testing.T) {
	h := newHarness(t, baseEnv(t))
	rec := h.post("/policy/preview", `{"policy":"{\"acls\":[1]}"}`)
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	b := jsonBody(t, rec)
	if b["valid"] != true || !strings.Contains(b["diff"].(string), "acls") {
		t.Errorf("preview %v", b)
	}
	h.api.checkErr = &headscale.APIError{Status: 400, Message: "bad acl"}
	b = jsonBody(t, h.post("/policy/preview", `{"policy":"x"}`))
	if b["valid"] != false || b["error"] != "bad acl" {
		t.Errorf("invalid preview %v", b)
	}
	if h.api.setCount() != 0 {
		t.Error("preview changed the policy")
	}
}

func TestApplyStaleBase409(t *testing.T) {
	h := newHarness(t, baseEnv(t))
	rec := h.post("/policy/apply", applyBody("new", "v0"))
	if rec.Code != 409 || !strings.Contains(jsonBody(t, rec)["detail"].(string), "changed since") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if h.api.setCount() != 0 {
		t.Error("stale apply reached headscale")
	}
}

func TestApplyWhilePending409(t *testing.T) {
	h := newHarness(t, baseEnv(t))
	if rec := h.apply(t, "one"); rec.Code != 200 {
		t.Fatal(rec.Body)
	}
	rec := h.apply(t, "two")
	if rec.Code != 409 || !strings.Contains(jsonBody(t, rec)["detail"].(string), "pending") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestApplyTooLarge413(t *testing.T) {
	env := baseEnv(t)
	env["POLICY_MAX_BYTES"] = "1024"
	h := newHarness(t, env)
	rec := h.post("/policy/apply", applyBody(strings.Repeat("a", 2*1024+8192+10), "v1"))
	if rec.Code != 413 || jsonBody(t, rec)["detail"] == nil {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if h.api.calls() != 0 {
		t.Error("headscale called")
	}
}

func TestApplyOversizePolicy413(t *testing.T) {
	env := baseEnv(t)
	env["POLICY_MAX_BYTES"] = "1024"
	h := newHarness(t, env)
	rec := h.post("/policy/apply", applyBody(strings.Repeat("a", 1025), "v1"))
	if rec.Code != 413 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if h.api.setCount() != 0 {
		t.Error("oversize policy was sent")
	}
}

func TestApplyInvalidJSONBody422(t *testing.T) {
	h := newHarness(t, baseEnv(t))
	for _, body := range []string{"", "{", "[]", `{"policy": 5}`} {
		rec := h.post("/policy/apply", body)
		if rec.Code != 422 || jsonBody(t, rec)["detail"] == nil {
			t.Errorf("%q: %d %s", body, rec.Code, rec.Body)
		}
	}
	if rec := h.post("/policy/apply", `{"policy":"x","base_updated_at":"v1","extra":1}`); rec.Code != 200 {
		t.Errorf("unknown fields must be ignored: %d %s", rec.Code, rec.Body)
	}
}

func TestApplyRejectedByHeadscale422WithMessage(t *testing.T) {
	h := newHarness(t, baseEnv(t))
	h.api.fail(&headscale.APIError{Status: 400, Message: "unknown group"})
	rec := h.apply(t, "bad")
	if rec.Code != 422 || jsonBody(t, rec)["detail"] != "unknown group" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if h.state(t)["pending"] != nil {
		t.Error("rejected change left pending")
	}
}

func TestApplyUncertain202(t *testing.T) {
	h := newHarness(t, baseEnv(t))
	h.api.fail(errors.New("connection reset"))
	h.api.breakGet = true
	base := h.state(t)["updated_at"].(string)
	rec := h.post("/policy/apply", applyBody("new", base))
	if rec.Code != 202 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	b := jsonBody(t, rec)
	if b["uncertain"] != true || b["change_id"] == nil || b["deadline"] == nil || b["detail"] == nil {
		t.Errorf("body %v", b)
	}
}

func TestApplyUnreachable502(t *testing.T) {
	h := newHarness(t, baseEnv(t))
	h.api.getErr = errors.New("dial tcp: refused")
	rec := h.post("/policy/apply", applyBody("x", "v1"))
	if rec.Code != 502 || jsonBody(t, rec)["detail"] != "headscale is unreachable or failed" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "refused") {
		t.Error("raw error leaked")
	}
}

func TestConfirmNothingPending409(t *testing.T) {
	h := newHarness(t, baseEnv(t))
	if rec := h.post("/policy/confirm", `{"change_id":1}`); rec.Code != 409 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestConfirmRequiresChangeID(t *testing.T) {
	h := newHarness(t, baseEnv(t))
	h.apply(t, "x")
	for _, b := range []string{"{}", `{"change_id":0}`, `{"change_id":-1}`, `{"change_id":"a"}`, ""} {
		if rec := h.post("/policy/confirm", b); rec.Code != 422 {
			t.Errorf("%q: %d", b, rec.Code)
		}
	}
	if h.state(t)["pending"] == nil {
		t.Error("confirmed without an id")
	}
}

func TestConfirmWrongIDAndLiveMismatchAre409(t *testing.T) {
	h := newHarness(t, baseEnv(t))
	h.apply(t, "x")
	if rec := h.post("/policy/confirm", `{"change_id":99}`); rec.Code != 409 || !strings.Contains(rec.Body.String(), "not the pending") {
		t.Errorf("wrong id: %d %s", rec.Code, rec.Body)
	}
	h.api.mu.Lock()
	h.api.text = "other"
	h.api.mu.Unlock()
	if rec := h.confirm(t); rec.Code != 409 || !strings.Contains(rec.Body.String(), "live policy") {
		t.Errorf("mismatch: %d %s", rec.Code, rec.Body)
	}
}

func TestConfirmAfterUncertainAndNotApplied409(t *testing.T) {
	h := newHarness(t, baseEnv(t))
	h.api.fail(errors.New("connection reset"))
	base := h.state(t)["updated_at"].(string)
	if rec := h.post("/policy/apply", applyBody("new", base)); rec.Code != 202 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if rec := h.confirm(t); rec.Code != 409 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestApplyEmptyUpdatedAtRefusedOverHTTP(t *testing.T) {
	h := newHarness(t, baseEnv(t))
	h.api.noVer = true
	rec := h.post("/policy/apply", applyBody("x", ""))
	if rec.Code != 422 || !strings.Contains(rec.Body.String(), "bootstrap") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestStateShowsAttemptsAndOverdue(t *testing.T) {
	env := baseEnv(t)
	st, err := OpenStore(env["POLICY_DB"], nil)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := st.Begin("alice", "edit", "orig", "changed", time.Now().Add(-time.Minute))
	st.MarkReverted(id, false)
	st.MarkReverted(id, false)
	st.Close()
	h := newHarness(t, env)
	p := h.state(t)["pending"].(map[string]any)
	if p["attempts"].(float64) != 2 || p["overdue"] != true {
		t.Errorf("pending %v", p)
	}
	h2 := newHarness(t, baseEnv(t))
	h2.apply(t, "x")
	p = h2.state(t)["pending"].(map[string]any)
	if p["attempts"].(float64) != 0 || p["overdue"] != false {
		t.Errorf("fresh pending %v", p)
	}
}

func TestEmptyAllowedHostsStopsStartup(t *testing.T) {
	env := baseEnv(t)
	delete(env, "ENROLL_ALLOWED_HOSTS")
	_, _, err := register(t, env, newFakeAPI("x"), nil)
	if err == nil || !strings.Contains(err.Error(), "ENROLL_ALLOWED_HOSTS") {
		t.Fatalf("err = %v", err)
	}
}

func TestWildcardAllowedHostsStopsStartup(t *testing.T) {
	env := baseEnv(t)
	env["ENROLL_ALLOWED_HOSTS"] = "node-control.example.com, *"
	_, _, err := register(t, env, newFakeAPI("x"), nil)
	if err == nil || !strings.Contains(err.Error(), "ENROLL_ALLOWED_HOSTS") {
		t.Fatalf("err = %v", err)
	}
}

func TestSuffixWildcardAccepted(t *testing.T) {
	env := baseEnv(t)
	env["ENROLL_ALLOWED_HOSTS"] = "*.example.com"
	if _, m, err := register(t, env, newFakeAPI("x"), nil); err != nil {
		t.Fatal(err)
	} else {
		m.(core.Stopper).Stop(context.Background())
	}
}

func TestBodyLimitAllowsEscapedPolicyAndRejectsBeyond(t *testing.T) {
	env := baseEnv(t)
	env["POLICY_MAX_BYTES"] = "10000"
	h := newHarness(t, env)
	text := strings.Repeat("\"\n", 4000) // 8000 bytes, about 16000 once escaped
	if rec := h.apply(t, text); rec.Code != 200 {
		t.Fatalf("escaped policy: %d %s", rec.Code, rec.Body)
	}
	h.confirm(t)
	if rec := h.apply(t, strings.Repeat("a", 10001)); rec.Code != 413 {
		t.Fatalf("maxBytes+1: %d", rec.Code)
	}
	if rec := h.post("/policy/apply", applyBody(strings.Repeat("a", 2*10000+8192+10), "v1")); rec.Code != 413 {
		t.Fatalf("over the body limit: %d", rec.Code)
	}
}

func TestRevertFlow(t *testing.T) {
	h := newHarness(t, baseEnv(t))
	h.apply(t, "second")
	h.confirm(t)
	id := int64(jsonBody(t, h.apply(t, "third"))["change_id"].(float64))
	h.confirm(t)
	rec := h.post("/policy/revert/"+itoa(id), "{}")
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if h.api.current() != "second" {
		t.Errorf("policy %q", h.api.current())
	}
	if rec := h.post("/policy/revert/abc", "{}"); rec.Code != 422 {
		t.Errorf("bad id: %d", rec.Code)
	}
	h.confirm(t)
	if rec := h.post("/policy/revert/9999", "{}"); rec.Code != 404 {
		t.Errorf("unknown id: %d %s", rec.Code, rec.Body)
	}
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

func TestStateNeverContainsPolicyTextInHistory(t *testing.T) {
	h := newHarness(t, baseEnv(t))
	h.apply(t, "SECRET-POLICY-TEXT-ONE")
	h.confirm(t)
	st := h.state(t)
	raw, _ := json.Marshal(map[string]any{"history": st["history"], "pending": st["pending"], "last_edit": st["last_edit"]})
	if bytes.Contains(raw, []byte("SECRET-POLICY-TEXT")) || bytes.Contains(raw, []byte(`{\"acls`)) {
		t.Errorf("policy text in %s", raw)
	}
	hist := st["history"].([]any)
	if len(hist) != 1 {
		t.Fatalf("history %v", hist)
	}
	e := hist[0].(map[string]any)
	for _, k := range []string{"id", "at", "actor", "reason", "state", "deadline"} {
		if _, ok := e[k]; !ok {
			t.Errorf("history entry lacks %s: %v", k, e)
		}
	}
	if e["actor"] != "alice" || st["last_edit"] == nil {
		t.Errorf("entry %v last_edit %v", e, st["last_edit"])
	}
}

func TestStateShowsPendingSecondsLeft(t *testing.T) {
	env := baseEnv(t)
	env["POLICY_REVERT_SECONDS"] = "300"
	h := newHarness(t, env)
	if st := h.state(t); st["pending"] != nil || st["last_edit"] != nil {
		t.Errorf("fresh state %v", st)
	}
	h.apply(t, "x")
	p := h.state(t)["pending"].(map[string]any)
	left := p["seconds_left"].(float64)
	if left < 290 || left > 300 {
		t.Errorf("seconds_left %v", left)
	}
	if p["actor"] != "alice" || p["id"] == nil || p["reason"] == nil {
		t.Errorf("pending %v", p)
	}
	if _, err := time.Parse(time.RFC3339, p["deadline"].(string)); err != nil {
		t.Error(err)
	}
}

func TestPageAndAssetsHaveSecurityHeaders(t *testing.T) {
	h := newHarness(t, baseEnv(t))
	for _, p := range []string{"/policy", "/policy/static/policy.js", "/policy/map", "/policy/static/map.js",
		"/policy/static/map.css", "/policy/static/vendor/cytoscape.min.js"} {
		rec := h.do("GET", p, adminAddr, "", false)
		if rec.Code != 200 || rec.Body.Len() == 0 {
			t.Fatalf("%s: %d", p, rec.Code)
		}
		want := map[string]string{
			"Content-Security-Policy": wantCSP,
			"X-Frame-Options":         "DENY",
			"X-Content-Type-Options":  "nosniff",
			"Cache-Control":           "no-store",
		}
		for k, v := range want {
			if got := rec.Header().Get(k); got != v {
				t.Errorf("%s %s = %q", p, k, got)
			}
		}
	}
	if ct := h.do("GET", "/policy/static/policy.js", adminAddr, "", false).Header().Get("Content-Type"); !strings.Contains(ct, "javascript") {
		t.Errorf("js content type %q", ct)
	}
	if rec := h.do("GET", "/policy/static/policy.css", adminAddr, "", false); rec.Code == 200 {
		t.Error("the old stylesheet is still served")
	}
}

func TestPageHasNoInlineScriptOrExternalReferences(t *testing.T) {
	h := newHarness(t, baseEnv(t))
	for _, p := range []string{"/policy", "/policy/static/policy.js", "/policy/map", "/policy/static/map.js", "/policy/static/map.css"} {
		body := strings.ToLower(h.do("GET", p, adminAddr, "", false).Body.String())
		for _, bad := range []string{"http://", "https://", "style=", "<style", "innerhtml"} {
			if strings.Contains(body, bad) {
				t.Errorf("%s contains %q", p, bad)
			}
		}
		if p == "/policy" || p == "/policy/map" {
			for _, part := range strings.Split(body, "<script")[1:] {
				tag, _, _ := strings.Cut(part, ">")
				if !strings.Contains(tag, "src=") || !strings.Contains(tag, "defer") {
					t.Errorf("script tag must be a deferred file: <script%s>", tag)
				}
			}
			// The map's one sheet holds the id that stops Cytoscape.js from inserting an inline style element.
			page := strings.Replace(body, `<link rel="stylesheet" id="__________cytoscape_stylesheet" href="/policy/static/map.css">`, "", 1)
			for _, bad := range []string{"<link", "<template"} {
				if strings.Contains(page, bad) {
					t.Errorf("page contains %q", bad)
				}
			}
		}
	}
}

func TestStartRunsWatcherRevertsPastDeadline(t *testing.T) {
	env := baseEnv(t)
	st, err := OpenStore(env["POLICY_DB"], nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Begin("alice", "edit", "orig", "changed", time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	st.Close()
	api := newFakeAPI("changed")
	_, m, err := register(t, env, api, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	begin := time.Now()
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if time.Since(begin) > time.Second {
		t.Error("Start did not return promptly")
	}
	deadline := time.Now().Add(3 * time.Second)
	for api.current() != "orig" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if api.current() != "orig" {
		t.Error("the past-deadline change was not reverted")
	}
	cancel()
	m.(core.Stopper).Stop(context.Background())
}

func TestStopWaitsForWatcherAndClosesStore(t *testing.T) {
	env := baseEnv(t)
	api := newFakeAPI("x")
	_, m, err := register(t, env, api, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := m.(core.Stopper).Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	pm := m.(*Module)
	select {
	case <-pm.watchDone:
	default:
		t.Error("watcher still running after Stop")
	}
	if _, err := pm.store.History(1); err == nil {
		t.Error("store still open after Stop")
	}
	// Stop bounded by its context when the watcher is never cancelled.
	_, m2, _ := register(t, baseEnv(t), api, nil)
	m2.Start(context.Background())
	sctx, scancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer scancel()
	begin := time.Now()
	m2.(core.Stopper).Stop(sctx)
	if time.Since(begin) > 2*time.Second {
		t.Error("Stop was not bounded by its context")
	}
}

func TestStopWithoutStartAndInactive(t *testing.T) {
	_, m, err := register(t, baseEnv(t), newFakeAPI("x"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.(core.Stopper).Stop(context.Background()); err != nil {
		t.Error(err)
	}
	mod := New(core.MapEnv(nil), newFakeAPI("x"))
	if err := mod.(core.Stopper).Stop(context.Background()); err != nil {
		t.Error(err)
	}
	if err := mod.Start(context.Background()); err != nil {
		t.Error(err)
	}
}

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *syncBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

func TestLogsNeverContainPolicyText(t *testing.T) {
	buf := &syncBuf{}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(old)
	api := newFakeAPI("PLAIN-OLD-TEXT")
	mux, m, err := register(t, baseEnv(t), api, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer m.(core.Stopper).Stop(context.Background())
	h := &harness{mux: mux, api: api}
	h.apply(t, "TOP-SECRET-NEW-TEXT")
	h.post("/policy/preview", `{"policy":"TOP-SECRET-PREVIEW"}`)
	api.checkErr = &headscale.APIError{Status: 400, Message: "boom"}
	h.post("/policy/preview", `{"policy":"TOP-SECRET-PREVIEW"}`)
	h.confirm(t)
	api.fail(&headscale.APIError{Status: 400, Message: "rejected"})
	h.apply(t, "TOP-SECRET-REJECTED")
	api.fail(errors.New("net down"))
	h.apply(t, "TOP-SECRET-ERRORED")
	h.post("/policy/apply", `{"policy": "TOP-SECRET-BAD`)
	h.do("GET", "/policy/state", otherAddr, "", false)
	out := buf.String()
	for _, s := range []string{"TOP-SECRET", "PLAIN-OLD-TEXT", "secret-key-value"} {
		if strings.Contains(out, s) {
			t.Errorf("logs contain %q:\n%s", s, out)
		}
	}
	_ = io.Discard
}

func TestHandled500RejectionIs422OverHTTP(t *testing.T) {
	h := newHarness(t, baseEnv(t))
	h.api.fail(handled500())
	rec := h.apply(t, "bad")
	if rec.Code != 422 || !strings.Contains(jsonBody(t, rec)["detail"].(string), "parsing policy") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if h.state(t)["pending"] != nil {
		t.Error("pending left behind")
	}
}

func TestEmptyPolicyIs422OverHTTP(t *testing.T) {
	h := newHarness(t, baseEnv(t))
	base := h.state(t)["updated_at"].(string)
	before := h.api.calls()
	rec := h.post("/policy/apply", applyBody("  ", base))
	if rec.Code != 422 || jsonBody(t, rec)["detail"] != "the policy is empty" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	b := jsonBody(t, h.post("/policy/preview", `{"policy":""}`))
	if b["valid"] != false || b["error"] != "the policy is empty" {
		t.Errorf("preview %v", b)
	}
	if h.api.calls() != before {
		t.Error("the API was called")
	}
}

func TestNavEntryWhenActive(t *testing.T) {
	h := newHarness(t, baseEnv(t))
	nav, ok := h.mod.(core.Navigator)
	if !ok {
		t.Fatal("the policy module does not implement core.Navigator")
	}
	items := nav.Nav()
	if len(items) != 1 || items[0].Label != "Policy" || items[0].Path != "/policy" || items[0].Order != 50 ||
		items[0].Group != "configure" || items[0].Icon != "policy" || items[0].Source != "policy" || items[0].Allow == nil {
		t.Fatalf("nav %+v", items)
	}
	if !items[0].Allow("alice") || items[0].Allow("mallory@example.net") {
		t.Fatal("the entry is not limited to POLICY_ADMIN_USERS")
	}
	if err := core.ValidateNavItem(items[0]); err != nil {
		t.Fatal(err)
	}
}

func TestNoNavEntryWhenInactive(t *testing.T) {
	env := baseEnv(t)
	delete(env, "POLICY_DB")
	_, m, err := register(t, env, newFakeAPI(`{}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if items := m.(core.Navigator).Nav(); len(items) != 0 {
		t.Fatalf("inactive module advertises %+v", items)
	}
}

// The core inserts its shell (same-origin script and stylesheet links) into admin pages: the page's
// policy must still let it load (the shell uses no inline style), while scripts stay restricted to same-origin files.
func TestPageWithTopBarKeepsScriptsStrict(t *testing.T) {
	h := newHarness(t, baseEnv(t))
	bar := core.NavMiddleware([]core.NavItem{{Label: "Nodes", Path: "/", Order: 10}, {Label: "Policy", Path: "/policy", Order: 50}}, nil, nil, h.mux)
	req := httptest.NewRequest("GET", "/policy", nil)
	req.RemoteAddr = adminAddr
	rec := httptest.NewRecorder()
	bar.ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "data-nc-nav") {
		t.Fatalf("top bar missing: %d", rec.Code)
	}
	csp := rec.Header().Get("Content-Security-Policy")
	if csp != ui.PageCSP || strings.Contains(csp, "unsafe-inline") {
		t.Errorf("the shell needs the page policy with no inline style: %q", csp)
	}
	if !strings.Contains(csp, "script-src 'self';") || strings.Contains(csp, "script-src 'self' 'unsafe") {
		t.Errorf("script-src must stay same-origin only: %q", csp)
	}
}

func TestRevertNowUndoesThePendingChange(t *testing.T) {
	h := newHarness(t, baseEnv(t))
	h.apply(t, "second")
	if h.api.current() != "second" {
		t.Fatalf("policy %q", h.api.current())
	}
	p, _ := h.state(t)["pending"].(map[string]any)
	id := int64(p["id"].(float64))
	if rec := h.post("/policy/revert-now", `{"change_id":`+itoa(id)+`}`); rec.Code != 204 || rec.Body.Len() != 0 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if h.api.current() == "second" {
		t.Fatalf("the pending policy is still live: %q", h.api.current())
	}
	st := h.state(t)
	if st["pending"] != nil {
		t.Fatalf("still pending: %v", st["pending"])
	}
	hist := st["history"].([]any)
	if hist[0].(map[string]any)["state"] != "reverted" {
		t.Fatalf("history = %v", hist)
	}
	// Nothing is pending any more, so a new change can start at once and the old id is refused.
	if rec := h.apply(t, "third"); rec.Code != 200 {
		t.Fatalf("apply after revert-now: %d %s", rec.Code, rec.Body)
	}
	if rec := h.post("/policy/revert-now", `{"change_id":`+itoa(id)+`}`); rec.Code != 409 {
		t.Fatalf("stale id: %d", rec.Code)
	}
}

func TestRevertNowRefusals(t *testing.T) {
	h := newHarness(t, baseEnv(t))
	if rec := h.post("/policy/revert-now", `{"change_id":1}`); rec.Code != 409 || !strings.Contains(rec.Body.String(), "no change is pending") {
		t.Errorf("nothing pending: %d %s", rec.Code, rec.Body)
	}
	h.apply(t, "second")
	if rec := h.post("/policy/revert-now", `{"change_id":99}`); rec.Code != 409 || !strings.Contains(rec.Body.String(), "not the pending") {
		t.Errorf("wrong id: %d %s", rec.Code, rec.Body)
	}
	for _, b := range []string{`{}`, `{"change_id":0}`, `{"change_id":-1}`, `{"change_id":"x"}`, `[`} {
		if rec := h.post("/policy/revert-now", b); rec.Code != 422 {
			t.Errorf("body %s: %d", b, rec.Code)
		}
	}
	if h.api.current() != "second" {
		t.Fatalf("a refused request changed the policy: %q", h.api.current())
	}
}

func TestBusyMessageTellsWhatToDo(t *testing.T) {
	h := newHarness(t, baseEnv(t))
	h.apply(t, "second")
	id := int64(h.state(t)["pending"].(map[string]any)["id"].(float64))
	rec := h.post("/policy/revert/"+itoa(id), "{}")
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), "confirm it or revert it now") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestPageOffersConfirmAndRevertNow(t *testing.T) {
	js := string(pageJS)
	for _, want := range []string{"/policy/confirm", "/policy/revert-now", "/policy/revert/", "/policy/state", "base_updated_at"} {
		if !strings.Contains(js, want) {
			t.Errorf("policy.js lacks %q", want)
		}
	}
	for _, bad := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "eval(", "confirm(", "prompt(", "alert(", "localStorage"} {
		if strings.Contains(js, bad) {
			t.Errorf("policy.js contains %q", bad)
		}
	}
}

func TestStatePendingCarriesAppliedAt(t *testing.T) {
	h := newHarness(t, baseEnv(t))
	before := time.Now().Add(-time.Second)
	h.apply(t, "second")
	p := h.state(t)["pending"].(map[string]any)
	at, err := time.Parse(time.RFC3339, p["applied_at"].(string))
	if err != nil {
		t.Fatalf("applied_at %v: %v", p["applied_at"], err)
	}
	if at.Before(before.Truncate(time.Second)) || at.After(time.Now().Add(time.Second)) {
		t.Errorf("applied_at %v is not the apply time", at)
	}
}

// A page loaded while the write was in flight must not count as fresh: applied_at is the end of the write
// attempt, not the start recorded in the history.
func TestStateAppliedAtIsTheEndOfTheWrite(t *testing.T) {
	h := newHarness(t, baseEnv(t))
	h.apply(t, "second")
	m := h.mod.(*Module)
	p, _, err := m.store.Pending()
	if err != nil {
		t.Fatal(err)
	}
	hist := h.state(t)["history"].([]any)[0].(map[string]any)
	begun, _ := time.Parse(time.RFC3339, hist["at"].(string))
	end := begun.Add(20 * time.Second)
	if _, err := m.store.db.Exec("UPDATE applied SET ts = ? WHERE change_id = ?", end.Unix(), p.ID); err != nil {
		t.Fatal(err)
	}
	got := h.state(t)["pending"].(map[string]any)["applied_at"]
	if got != end.UTC().Format(time.RFC3339) {
		t.Errorf("applied_at %v, want the end of the write %v (begin %v)", got, end.UTC().Format(time.RFC3339), hist["at"])
	}
}

func TestStateOmitsAppliedAtWhenNotRecorded(t *testing.T) {
	h := newHarness(t, baseEnv(t))
	h.apply(t, "second")
	m := h.mod.(*Module)
	if _, err := m.store.db.Exec("DELETE FROM applied"); err != nil {
		t.Fatal(err)
	}
	p := h.state(t)["pending"].(map[string]any)
	if _, ok := p["applied_at"]; ok {
		t.Errorf("applied_at present without a record: %v", p)
	}
}

func TestStatePendingCarriesTheChangeDiff(t *testing.T) {
	h := newHarness(t, baseEnv(t))
	h.apply(t, `{"acls":[],"groups":{}}`)
	p := h.state(t)["pending"].(map[string]any)
	d, _ := p["diff"].(string)
	if !strings.Contains(d, "+") || !strings.Contains(d, "groups") {
		t.Errorf("pending diff %q", d)
	}
	h.confirm(t)
	if h.state(t)["pending"] != nil {
		t.Error("still pending")
	}
}

// The page script runs under node against a small DOM stand-in (skipped when node is missing).
func TestPolicyPageSelfTest(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	args := []string{"testdata/policy_selftest.js", "../ui/static/hl.js", "../ui/static/shell.js", "static/policy.js"}
	if out, err := exec.Command(node, args...).CombinedOutput(); err != nil {
		t.Fatalf("self-test failed: %v\n%s", err, out)
	}
	if out, err := exec.Command(node, "--check", "static/policy.js").CombinedOutput(); err != nil {
		t.Fatalf("node --check: %v\n%s", err, out)
	}
}
