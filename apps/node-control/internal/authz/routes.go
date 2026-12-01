package authz

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/valentinalexeev/headlamp/apps/node-control/internal/core"
)

// Kind says how a route is checked.
type Kind int

const (
	// KindPerm needs the caller to hold Rule.Perm.
	KindPerm Kind = iota
	// KindAnyUser needs a human caller with at least one permission. The handler filters what it shows by login
	// (attention, activity, search).
	KindAnyUser
	// KindOpen is not checked: health and static assets, which hold no data.
	KindOpen
	// KindMachine is checked by the module itself, by tailnet tag (funnel-ingress). No human may use it.
	KindMachine
	// KindHuman needs a human (untagged) tailnet caller and no permission: the OIDC sign-in (#366),
	// which must work before the caller holds a permission. The handler checks WhoIs again itself.
	KindHuman
)

// Rule is the check for one admin route.
type Rule struct {
	Kind Kind
	Perm Perm
	// Sensitive marks a route that asks for a recent sign-in on the console on HTTPS when
	// re-authentication is on (#469): a key, grant, role, secret or policy change.
	Sensitive bool
}

func need(f Feature, l Level) Rule { return Rule{Kind: KindPerm, Perm: Perm{f, l}} }

// reauth is r marked Sensitive.
func reauth(r Rule) Rule { r.Sensitive = true; return r }

var (
	open    = Rule{Kind: KindOpen}
	anyUser = Rule{Kind: KindAnyUser}
	machine = Rule{Kind: KindMachine}
	human   = Rule{Kind: KindHuman}
)

// Routes is the permission of every admin route, by its exact ServeMux pattern. A route that is not here makes
// the server refuse to start (core.Mux.Seal). Keep it in the order of the features.
var Routes = map[string]Rule{
	// core
	"GET /healthz": open,
	// #366: the OIDC sign-in. The handlers check WhoIs themselves (a human tailnet caller only):
	// the routes must work before the caller holds any permission, since the sign-in gives it.
	"GET /auth/login":                human,
	"GET /auth/callback":             human,
	"POST /auth/logout":              human,
	"GET /auth/me":                   human,
	"GET /_attention.json":           anyUser,
	"GET /_activity.json":            anyUser,
	"GET /_search.json":              anyUser,
	"POST /_attention/acknowledge":   anyUser,
	"POST /_attention/unacknowledge": anyUser,

	// overview
	"GET /{$}":                  need(FeatureOverview, LevelView),
	"GET /overview/overview.js": open,
	"GET /activity":             need(FeatureAudit, LevelView),
	"GET /activity/activity.js": open,
	"GET /tailnet/status":       need(FeatureOverview, LevelView),
	"GET /fleet.json":           need(FeatureOverview, LevelView),
	"GET /fleet":                need(FeatureOverview, LevelView),
	"GET /fleet/fleet.js":       open,

	// nodes
	"GET /nodes":             need(FeatureNodes, LevelView),
	"GET /nodes/nodes.js":    open,
	"GET /nodes.json":        need(FeatureNodes, LevelView),
	"GET /status":            need(FeatureNodes, LevelView),
	"GET /nodes/{id}/status": need(FeatureNodes, LevelView),
	"POST /nodes/{id}/start": need(FeatureNodes, LevelOperate),
	"POST /nodes/{id}/stop":  need(FeatureNodes, LevelOperate),
	// #401: every headscale node, and expiring one.
	// Admin only: the list names the devices of people too.
	"GET /nodes/tailnet.json":           need(FeatureNodes, LevelAdmin),
	"POST /nodes/tailnet/{hsid}/expire": need(FeatureNodes, LevelAdmin),

	// enroll
	"GET /enroll":                             need(FeatureEnroll, LevelView),
	"GET /enroll/static/enroll.js":            open,
	"GET /enroll/qrcode.js":                   open,
	"GET /enroll/approve":                     need(FeatureEnroll, LevelOperate),
	"GET /enroll/static/approve.js":           open,
	"GET /enroll/static/tailnet.js":           open,
	"GET /enroll/devices":                     need(FeatureEnroll, LevelView),
	"POST /enroll/devices":                    need(FeatureEnroll, LevelOperate),
	"GET /enroll/devices/{id}":                need(FeatureEnroll, LevelView),
	"DELETE /enroll/devices/{id}":             need(FeatureEnroll, LevelOperate),
	"POST /enroll/devices/{id}/links":         need(FeatureEnroll, LevelOperate),
	"POST /enroll/devices/{id}/revoke":        need(FeatureEnroll, LevelOperate),
	"POST /enroll/devices/{id}/extend":        need(FeatureEnroll, LevelOperate),
	"POST /enroll/devices/{id}/rotate-secret": reauth(need(FeatureEnroll, LevelOperate)),
	"POST /enroll/sync":                       need(FeatureEnroll, LevelOperate),
	"GET /enroll/ingresses":                   need(FeatureEnroll, LevelView),
	"POST /enroll/ingresses/{name}/approve":   reauth(need(FeatureEnroll, LevelAdmin)),
	"POST /enroll/ingresses/{name}/unapprove": need(FeatureEnroll, LevelAdmin),
	"GET /enroll/tailnet-acl":                 need(FeatureEnroll, LevelView),
	"GET /enroll/people":                      need(FeatureEnroll, LevelView),
	"POST /enroll/people/{sub}/lock":          need(FeatureEnroll, LevelAdmin),
	"POST /enroll/people/{sub}/unlock":        need(FeatureEnroll, LevelAdmin),
	"GET /enroll/static/invites.js":           open,
	"GET /enroll/invites":                     need(FeatureEnroll, LevelView),
	// An invitation lets a new person in: a relay device and a tailnet key.
	"POST /enroll/invites":             reauth(need(FeatureEnroll, LevelAdmin)),
	"POST /enroll/invites/{id}/revoke": need(FeatureEnroll, LevelOperate),
	"POST /enroll/tailnet-acl":         reauth(need(FeatureEnroll, LevelAdmin)),
	// tailnet grants (#139): view to read, admin to change
	"GET /enroll/tailnet-grants":                   need(FeatureEnroll, LevelView),
	"POST /enroll/tailnet-grants/mode":             reauth(need(FeatureEnroll, LevelAdmin)),
	"POST /enroll/tailnet-grants/targets":          reauth(need(FeatureEnroll, LevelAdmin)),
	"DELETE /enroll/tailnet-grants/targets/{name}": reauth(need(FeatureEnroll, LevelAdmin)),
	"POST /enroll/tailnet-grants/subject":          reauth(need(FeatureEnroll, LevelAdmin)),
	"POST /enroll/tailnet-grants/convert":          reauth(need(FeatureEnroll, LevelAdmin)),
	// bridge selection console (#314), only with ENROLL_SELECTION_UI=1
	"GET /enroll/selection":           need(FeatureEnroll, LevelView),
	"GET /enroll/static/selection.js": open,
	"GET /enroll/selection/state":     need(FeatureEnroll, LevelView),
	"GET /enroll/selection/export":    need(FeatureEnroll, LevelView),
	"POST /enroll/selection/preview":  need(FeatureEnroll, LevelAdmin),
	"POST /enroll/selection/apply":    reauth(need(FeatureEnroll, LevelAdmin)),
	"POST /enroll/selection/revert":   need(FeatureEnroll, LevelAdmin),
	// tailguard WireGuard peers (#393), only with TAILGUARD_DB. The pull is the node's: checked by
	// tag and node name.
	"GET /tailguard":                         need(FeatureEnroll, LevelView),
	"GET /tailguard/static/tailguard.js":     open,
	"GET /tailguard/state.json":              need(FeatureEnroll, LevelView),
	"POST /tailguard/nodes/{name}/approve":   reauth(need(FeatureEnroll, LevelAdmin)),
	"POST /tailguard/nodes/{name}/unapprove": need(FeatureEnroll, LevelAdmin),
	"DELETE /tailguard/nodes/{name}":         need(FeatureEnroll, LevelAdmin),
	"POST /tailguard/peers":                  need(FeatureEnroll, LevelOperate),
	"POST /tailguard/peers/{id}/revoke":      need(FeatureEnroll, LevelOperate),
	"POST /tailguard/peers/{id}/rotate":      reauth(need(FeatureEnroll, LevelOperate)),
	"POST /tailguard/peers/{id}/extend":      need(FeatureEnroll, LevelOperate),
	"POST /tailguard/v1/pull":                machine,

	// tasks
	"GET /tasks":                       need(FeatureTasks, LevelView),
	"GET /tasks/static/tasks.js":       open,
	"GET /tasks.json":                  need(FeatureTasks, LevelView),
	"GET /tasks/{id}":                  need(FeatureTasks, LevelView),
	"GET /tasks/{id}/runs":             need(FeatureTasks, LevelView),
	"GET /runs/{id}":                   need(FeatureTasks, LevelView),
	"POST /tasks/{id}/run":             need(FeatureTasks, LevelOperate),
	"DELETE /runs/{id}":                need(FeatureTasks, LevelOperate),
	"GET /tasks/config":                need(FeatureTasks, LevelView),
	"PUT /tasks/config":                need(FeatureTasks, LevelAdmin),
	"GET /tasks/secrets":               reauth(need(FeatureTasks, LevelAdmin)),
	"PUT /tasks/secrets":               reauth(need(FeatureTasks, LevelAdmin)),
	"GET /sessions":                    need(FeatureTasks, LevelView),
	"GET /sessions/static/sessions.js": open,
	"GET /sessions.json":               need(FeatureTasks, LevelView),
	"POST /sessions/{node}/start":      need(FeatureTasks, LevelOperate),
	"POST /sessions/{node}/stop":       need(FeatureTasks, LevelOperate),

	// policy
	"GET /policy":                                need(FeaturePolicy, LevelView),
	"GET /policy/static/policy.js":               open,
	"GET /policy/map":                            need(FeaturePolicy, LevelView),
	"GET /policy/static/map.js":                  open,
	"GET /policy/static/map.css":                 open,
	"GET /policy/static/vendor/cytoscape.min.js": open,
	"GET /policy/state":                          need(FeaturePolicy, LevelView),
	"GET /policy/api/map":                        need(FeaturePolicy, LevelView),
	"POST /policy/preview":                       need(FeaturePolicy, LevelView),
	// The reachability diff of a draft (#431): it reads the draft and changes nothing, as preview.
	"POST /policy/api/map/preview": need(FeaturePolicy, LevelView),
	"POST /policy/apply":           reauth(need(FeaturePolicy, LevelAdmin)),
	"POST /policy/confirm":         need(FeaturePolicy, LevelAdmin),
	"POST /policy/revert/{id}":     reauth(need(FeaturePolicy, LevelAdmin)),
	"POST /policy/revert-now":      need(FeaturePolicy, LevelAdmin),

	// funnel
	"GET /funnel":                          need(FeatureFunnel, LevelView),
	"GET /funnel/static/funnel.js":         open,
	"GET /funnel/static/config.js":         open,
	"GET /funnel/state":                    need(FeatureFunnel, LevelView),
	"GET /funnel/config":                   need(FeatureFunnel, LevelView),
	"GET /funnel/audit":                    need(FeatureFunnel, LevelView),
	"GET /funnel/namespaces/{name}/keys":   reauth(need(FeatureFunnel, LevelAdmin)),
	"POST /funnel/namespaces":              need(FeatureFunnel, LevelAdmin),
	"PATCH /funnel/namespaces/{name}":      need(FeatureFunnel, LevelAdmin),
	"DELETE /funnel/namespaces/{name}":     need(FeatureFunnel, LevelAdmin),
	"POST /funnel/namespaces/{name}/keys":  reauth(need(FeatureFunnel, LevelAdmin)),
	"DELETE /funnel/keys/{id}":             need(FeatureFunnel, LevelAdmin),
	"POST /funnel/routes":                  need(FeatureFunnel, LevelAdmin),
	"DELETE /funnel/routes/{ns}/{service}": need(FeatureFunnel, LevelAdmin),
	"POST /funnel/blocks":                  need(FeatureFunnel, LevelAdmin),
	"DELETE /funnel/blocks/{ns}/{service}": need(FeatureFunnel, LevelAdmin),
	"GET /ingress/v1/config":               machine,
	"POST /ingress/v1/state":               machine,
	// tailnet DNS (#286): names node-control answers for bridges and tailnet devices
	"GET /dns/state":             need(FeatureDNS, LevelView),
	"POST /dns/records":          need(FeatureDNS, LevelAdmin),
	"PUT /dns/records/{name}":    need(FeatureDNS, LevelAdmin),
	"DELETE /dns/records/{name}": need(FeatureDNS, LevelAdmin),
	// tailnet DNS zones and the console page (#285)
	"POST /dns/zones":          need(FeatureDNS, LevelAdmin),
	"DELETE /dns/zones/{name}": need(FeatureDNS, LevelAdmin),
	"GET /dns":                 need(FeatureDNS, LevelView),
	"GET /dns/static/dns.js":   need(FeatureDNS, LevelView),
	// serve (#117): a service is a name plus the pre-auth key its proxies join with
	"GET /serve/state":                       need(FeatureServe, LevelView),
	"POST /serve/services":                   need(FeatureServe, LevelAdmin),
	"DELETE /serve/services/{id}":            need(FeatureServe, LevelAdmin),
	"POST /serve/services/{id}/keys":         reauth(need(FeatureServe, LevelAdmin)),
	"DELETE /serve/services/{id}/keys/{key}": need(FeatureServe, LevelAdmin),
	"GET /serve/ca.crt":                      open,
	"GET /serve":                             need(FeatureServe, LevelView),
	"GET /serve/static/serve.js":             need(FeatureServe, LevelView),
	"POST /serve/v1/cert":                    machine,

	// admin: roles and grants (#123)
	"GET /admin":                  need(FeatureAdmin, LevelView),
	"GET /admin/static/access.js": need(FeatureAdmin, LevelView),
	"GET /admin/state":            need(FeatureAdmin, LevelView),
	"GET /admin/export":           need(FeatureAdmin, LevelView),
	"GET /admin/audit":            need(FeatureAudit, LevelView),
	"POST /admin/grants":          reauth(need(FeatureAdmin, LevelAdmin)),
	"PUT /admin/roles/{name}":     reauth(need(FeatureAdmin, LevelAdmin)),
	"DELETE /admin/roles/{name}":  reauth(need(FeatureAdmin, LevelAdmin)),
	"POST /admin/import":          reauth(need(FeatureAdmin, LevelAdmin)),
}

// SensitivePatterns returns the routes that ask for a recent sign-in (#469): the routes marked
// Sensitive in Routes, changed by overrides. overrides is a comma list of exact patterns: a
// pattern adds the route, "-" before a pattern removes it. A pattern that is not in Routes, or a
// route without a permission check (open, machine, the sign-in itself), is an error.
func SensitivePatterns(overrides string) (map[string]bool, error) {
	out := map[string]bool{}
	for p, r := range Routes {
		if r.Sensitive {
			out[p] = true
		}
	}
	for _, f := range strings.Split(overrides, ",") {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		remove := strings.HasPrefix(f, "-")
		p := strings.Join(strings.Fields(strings.TrimPrefix(f, "-")), " ")
		r, ok := Routes[p]
		if !ok {
			return nil, fmt.Errorf("unknown admin route %q", p)
		}
		if r.Kind != KindPerm && r.Kind != KindAnyUser {
			return nil, fmt.Errorf("admin route %q has no permission check: it cannot ask for a "+
				"new sign-in", p)
		}
		if remove {
			delete(out, p)
		} else {
			out[p] = true
		}
	}
	return out, nil
}

// Authorizer is the core.Authorizer of the admin listener. Open is the transition mode of #122 decision 3: when
// true and the policy grants nothing, KindPerm and KindAnyUser routes pass for every human caller, as they did
// before; a policy with any grant always applies.
type Authorizer struct {
	Policy  *Policy
	Tailnet core.Tailnet
	Log     *slog.Logger
	Open    bool
	Rules   map[string]Rule // nil means Routes
}

type subjectKey struct{}

// SubjectFrom returns the caller set by the Authorizer, if any.
func SubjectFrom(ctx context.Context) (Subject, bool) {
	s, ok := ctx.Value(subjectKey{}).(Subject)
	return s, ok
}

// Wrap implements core.Authorizer.
func (a *Authorizer) Wrap(pattern string, h http.Handler) (http.Handler, error) {
	rules := a.Rules
	if rules == nil {
		rules = Routes
	}
	r, ok := rules[pattern]
	if !ok {
		return nil, fmt.Errorf("no permission for %q", pattern)
	}
	if r.Kind == KindOpen || r.Kind == KindMachine {
		return h, nil
	}
	log := a.Log
	if log == nil {
		log = slog.Default()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		login, tags, err := a.Tailnet.WhoIs(req.Context(), req.RemoteAddr)
		l := NormalizeLogin(login)
		switch {
		case err != nil:
			deny(w, log, "whois_error")
			return
		case len(tags) > 0 || l == "tagged-devices" || l == "":
			deny(w, log, "tagged")
			return
		}
		s := subjectOf(l)
		if r.Kind != KindHuman && (!a.Open || !a.Policy.Empty()) {
			switch r.Kind {
			case KindAnyUser:
				if len(a.Policy.Role(s)) == 0 {
					deny(w, log, "no_role")
					return
				}
			case KindPerm:
				if !a.Policy.Can(s, r.Perm) {
					deny(w, log, "missing_"+strings.ReplaceAll(r.Perm.String(), ".", "_"))
					return
				}
			}
		}
		ctx := context.WithValue(req.Context(), subjectKey{}, s)
		ctx = context.WithValue(ctx, loginKey, l)
		h.ServeHTTP(w, req.WithContext(ctx))
	}), nil
}
