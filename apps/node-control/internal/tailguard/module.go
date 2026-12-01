// Package tailguard manages the WireGuard peers of tailguard nodes (#393): which client may connect
// to which node,
// with an owner, an expiry, revoke and an audit entry for each one.
//
// The node is unattended and node-control never connects to it. Its peer agent pulls the peer set
// over the tailnet (POST /tailguard/v1/pull). node-control knows the caller by WhoIs: the node must
// carry TAILGUARD_TAG, and it gets only its own peers. The node reports the public key of its
// WireGuard server; it gets peers only after an operator
// approved that key, and again after an approval of a changed key.
//
// Client keys are derived from ENROLL_SECRET_KEY, the node, the peer id and the epoch, so no
// private key is stored. A client can also bring its own public key (#393 decision 2). Rotate moves
// the peer to the next epoch.
//
// The module is active only when TAILGUARD_DB is set (off by default, #200).
package tailguard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/valentinalexeev/headlamp/apps/node-control/internal/authz"
	"github.com/valentinalexeev/headlamp/apps/node-control/internal/core"
)

const (
	// errPrefix starts every start-up error of the module.
	errPrefix = "tailguard peers enabled (TAILGUARD_DB set) but "
	// navOrder puts the menu item after bridge selection.
	navOrder = 47

	defaultTag       = "tag:tailguard"
	defaultPeerDays  = 90
	defaultMaxDays   = 365
	defaultStale     = 10 * time.Minute
	maxReportPeers   = 1024
	maxReportStrings = 200
)

// Settings is the module configuration read from TAILGUARD_* variables.
type Settings struct {
	DBPath     string
	Tag        string        // the tag a tailguard node carries; only it may pull
	PeerDays   int           // default validity of a new peer
	MaxDays    int           // the longest validity an operator may give
	StaleAfter time.Duration // a node that has not pulled for this long is an attention item
	Key        []byte        // ENROLL_SECRET_KEY
}

// SettingsFromEnv reads and validates the configuration. It returns nil, nil when TAILGUARD_DB is
// unset. Errors
// name the variable and never contain its value.
func SettingsFromEnv(env core.Env) (*Settings, error) {
	db := strings.TrimSpace(env.Getenv("TAILGUARD_DB"))
	if db == "" {
		return nil, nil
	}
	s := &Settings{DBPath: db, Tag: strings.TrimSpace(env.Default("TAILGUARD_TAG", defaultTag))}
	if !strings.HasPrefix(s.Tag, "tag:") || len(s.Tag) == len("tag:") ||
		strings.ContainsAny(s.Tag, " \t,") {
		return nil, errors.New("TAILGUARD_TAG must start with \"tag:\" and name one tag")
	}
	var err error
	if s.PeerDays, err = intEnv(env, "TAILGUARD_PEER_DAYS", defaultPeerDays); err != nil {
		return nil, err
	}
	if s.MaxDays, err = intEnv(env, "TAILGUARD_MAX_PEER_DAYS", defaultMaxDays); err != nil {
		return nil, err
	}
	if s.PeerDays > s.MaxDays {
		return nil, errors.New("TAILGUARD_PEER_DAYS must not be more than TAILGUARD_MAX_PEER_DAYS")
	}
	s.StaleAfter = defaultStale
	if v := strings.TrimSpace(env.Getenv("TAILGUARD_STALE_AFTER")); v != "" {
		if s.StaleAfter, err = time.ParseDuration(v); err != nil || s.StaleAfter < time.Minute {
			return nil, errors.New(
				"TAILGUARD_STALE_AFTER must be a duration of at least 1m, for example 10m",
			)
		}
	}
	s.Key = []byte(env.Getenv("ENROLL_SECRET_KEY"))
	if len(s.Key) < minKey {
		return nil, errors.New(errPrefix + "ENROLL_SECRET_KEY is shorter than 16 bytes")
	}
	return s, nil
}

func intEnv(env core.Env, key string, def int) (int, error) {
	v := strings.TrimSpace(env.Getenv(key))
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > 3650 {
		return 0, fmt.Errorf("%s must be a whole number of days from 1 to 3650", key)
	}
	return n, nil
}

// Option configures the module.
type Option func(*Module)

// WithAudit gives the module the audit log of node-control. The log is fetched when an action runs,
// because the store that backs it opens at Register. A nil function, or one returning nil, writes
// an "audit" log line instead.
func WithAudit(f func() core.AuditLog) Option { return func(m *Module) { m.audit = f } }

// Module is the tailguard peer surface: the pull endpoint for the nodes and the admin API for
// humans.
type Module struct {
	env   core.Env
	s     *Settings
	st    *Store
	tn    core.Tailnet
	audit func() core.AuditLog
	log   *slog.Logger
	now   func() time.Time
}

// New returns the module.
func New(env core.Env, opts ...Option) core.Module {
	m := &Module{env: env, now: time.Now}
	for _, o := range opts {
		o(m)
	}
	return m
}

func (m *Module) Name() string { return "tailguard" }

// Register opens the store and adds the routes. With TAILGUARD_DB unset it adds nothing.
func (m *Module) Register(r *core.Routes) error {
	s, err := SettingsFromEnv(m.env)
	if err != nil {
		return err
	}
	if s == nil {
		return nil
	}
	hosts := m.env.List("ENROLL_ALLOWED_HOSTS")
	if len(hosts) == 0 || slices.Contains(hosts, "*") {
		return errors.New(errPrefix + "ENROLL_ALLOWED_HOSTS is empty or contains \"*\"; " +
			"list the host names the admin listener answers to")
	}
	if r.Tailnet == nil {
		return errors.New(errPrefix + "the core has no tailnet node to identify callers")
	}
	if _, ok := r.Tailnet.(core.NodeNamer); !ok {
		return errors.New(errPrefix + "the tailnet node cannot name its callers")
	}
	st, err := OpenStore(context.Background(), s.DBPath)
	if err != nil {
		return err
	}
	m.s, m.st, m.tn = s, st, r.Tailnet
	m.log = r.Log
	if m.log == nil {
		m.log = slog.Default()
	}
	if !authz.AnyoneCan(authz.P(authz.FeatureEnroll, authz.LevelAdmin), authz.Allowed{}) {
		// Not an error: the routes are safe, they only let nobody in. ADMIN_USERS or ADMIN_CONFIG
		// fixes it.
		m.log.Warn("tailguard peers: nobody holds enroll.admin (ADMIN_USERS or ADMIN_CONFIG), " +
			"so nobody can approve a node")
	}
	m.register(r.Admin)
	return nil
}

// Start has no background work: the nodes pull.
func (m *Module) Start(context.Context) error { return nil }

// Stop closes the store after the HTTP servers have drained.
func (m *Module) Stop(context.Context) error {
	if m.st == nil {
		return nil
	}
	return m.st.Close()
}

// Nav puts the page in the console; an inactive module advertises nothing.
func (m *Module) Nav() []core.NavItem {
	if m.st == nil {
		return nil
	}
	return []core.NavItem{
		{
			Label: "WireGuard peers", Path: "/tailguard", Order: navOrder, Group: "operate", Icon: "key",
			Source: "tailguard",
			Allow:  authz.NavAllow(authz.P(authz.FeatureEnroll, authz.LevelView)),
		},
	}
}

// record writes an audit entry. detail never holds a key.
func (m *Module) record(actor, action, detail string) {
	if m.audit != nil {
		if a := m.audit(); a != nil {
			if err := a.Audit(actor, action, detail); err == nil {
				return
			}
		}
	}
	m.log.Info("audit", "actor", actor, "action", action, "detail", detail)
}

func marshalReport(r Report) (string, error) {
	b, err := json.Marshal(r)
	return string(b), err
}

func unmarshalReport(s string, r *Report) error { return json.Unmarshal([]byte(s), r) }
