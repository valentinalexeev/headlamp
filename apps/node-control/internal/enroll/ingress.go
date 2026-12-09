package enroll

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

// Ingress is one ingress node: where its clients connect, its Reality parameters and how the
// controller reaches its agent. Name is the stable identifier shown on the page and used for the
// agent token variable and for headscale discovery.
type Ingress struct {
	Name      string `json:"name"`
	Host      string `json:"host"`
	PublicKey string `json:"public_key"`
	ShortID   string `json:"short_id"`
	SNI       string `json:"sni"`
	Port      int    `json:"port"`
	AgentURL  string `json:"agent_url"`
	TokenEnv  string `json:"token_env"`
	// UUIDs is "base" (the stored device UUIDs) or "derived" (computed per ingress, see UUIDFor).
	UUIDs string `json:"uuids"`
	// Node is the tailnet name of the machine this bridge runs on, when that differs from Name. Optional.
	Node string `json:"node,omitempty"`
	// Intermittent says the bridge is expected to come and go: an unreachable agent is a notice, not a risk. Optional.
	Intermittent bool `json:"intermittent,omitempty"`
	// Hy2Port is the public UDP port of the bridge's Hysteria 2 inbound (#110). 0: the bridge has none.
	Hy2Port int `json:"hy2_port,omitempty"`
	// Hy2Obfs is the Salamander password, from HY2_OBFS_<NAME> (see hy2Var). Never in config, info or fingerprint.
	Hy2Obfs string `json:"-"`
	// TailnetAccess is "off" (the default, "" too), "all" or "grants". With "all", every credential
	// of this bridge may reach the tailnet through the bridge's tailscaled (#132), and the
	// headscale ACL for tag:ingress decides which hosts. With "grants" (#139), only the credentials
	// of devices with a grant may, each grant group through its own tailnet identity. The console
	// can override the value per bridge.
	TailnetAccess string `json:"tailnet_access,omitempty"`
	// Group is an optional neutral label (#313). Bridges with a group make one urltest group
	// each in a device profile, under one top-level group. "": no group.
	Group string `json:"group,omitempty"`
	// XHTTP is the bridge's XHTTP inbound behind an HTTP edge (#520). nil: the bridge has none.
	XHTTP *XHTTP `json:"xhttp,omitempty"`
}

// XHTTP is what a client needs to reach a bridge's XHTTP inbound through the HTTP edge. Uploads
// always go as GET requests with the data in the DataKey header (mode packet-up).
type XHTTP struct {
	EdgeHost         string `json:"edge_host"`
	Path             string `json:"path"`
	DataKey          string `json:"data_key"`
	MaxEachPostBytes int    `json:"max_each_post_bytes"`
	// Enc is the client half of the VLESS Encryption pair, from XHTTP_ENC_<NAME> (see xhttpVar).
	// Never in config, info or fingerprint. Without it the profiles leave the XHTTP outbound out:
	// the bridge refuses VLESS without encryption.
	Enc string `json:"-"`
}

// Default XHTTP values, the same as the bridge's.
const (
	xhttpDataKey          = "X-Data"
	xhttpMaxEachPostBytes = 12000
)

var (
	xhttpPathRe = regexp.MustCompile(`^/[A-Za-z0-9]{16,64}$`)
	xhttpKeyRe  = regexp.MustCompile(`^X-[A-Za-z0-9-]{1,40}$`)
	xhttpEncRe  = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
)

// xhttpVar is the variable that holds the client half of the VLESS Encryption pair of a bridge.
func xhttpVar(name string) string {
	return "XHTTP_ENC_" + strings.ToUpper(strings.ReplaceAll(name, "-", "_"))
}

// parseXHTTP reads the "xhttp" object of a bridge.
func parseXHTTP(v json.RawMessage) (*XHTTP, error) {
	var raw map[string]json.RawMessage
	if json.Unmarshal(v, &raw) != nil || raw == nil {
		return nil, errors.New("xhttp must be an object")
	}
	for k := range raw {
		if k != "edge_host" && k != "path" && k != "data_key" && k != "max_each_post_bytes" {
			return nil, errors.New("xhttp has an unknown key")
		}
	}
	x := &XHTTP{DataKey: xhttpDataKey, MaxEachPostBytes: xhttpMaxEachPostBytes}
	var ok bool
	x.EdgeHost, ok = rawString(raw["edge_host"])
	if !ok || !validDNSName(x.EdgeHost) || !strings.Contains(x.EdgeHost, ".") {
		return nil, errors.New("xhttp.edge_host must be a DNS name")
	}
	if x.Path, ok = rawString(raw["path"]); !ok || !xhttpPathRe.MatchString(x.Path) {
		return nil, errors.New("xhttp.path must be / and 16-64 letters or digits")
	}
	if v, present := raw["data_key"]; present {
		if x.DataKey, ok = rawString(v); !ok || !xhttpKeyRe.MatchString(x.DataKey) {
			return nil, errors.New("xhttp.data_key must be an X- header name")
		}
	}
	if v, present := raw["max_each_post_bytes"]; present {
		n, err := parseIntLiteral(v)
		if err != nil || n < 1000 || n > 24000 {
			return nil, errors.New("xhttp.max_each_post_bytes must be an integer 1000-24000")
		}
		x.MaxEachPostBytes = n
	}
	return x, nil
}

// Tailnet access values of a bridge.
const (
	TailnetOff = "off"
	TailnetAll = "all"
)

// GrantsTailnet says whether the bridge gives its clients tailnet access.
func (in Ingress) GrantsTailnet() bool { return in.TailnetAccess == TailnetAll }

// hy2Var is the variable that holds the Salamander password of a bridge.
func hy2Var(name string) string {
	return "HY2_OBFS_" + strings.ToUpper(strings.ReplaceAll(name, "-", "_"))
}

// IngressConfig is the parsed ENROLL_CONFIG: one or more ingresses, the host that serves
// subscription and one-time links, and the neutral label of the import links.
type IngressConfig struct {
	ProfileName string    `json:"profile_name"`
	LinkHost    string    `json:"link_host"`
	Ingresses   []Ingress `json:"ingresses"`
	// Targets are the named tailnet targets of enroll.json (#139), for bridges in grants mode.
	Targets []TailnetTarget `json:"tailnet_targets,omitempty"`
	// Clients are the apps the self-service picker page offers, in order, with their store links.
	// Empty: every app of the catalog, without store links.
	Clients []ClientChoice `json:"clients,omitempty"`
	// Selection tunes how a device profile chooses between bridges (#313). Zero: the defaults.
	Selection Selection `json:"-"`

	key []byte // ENROLL_SECRET_KEY, set by WithKey; never serialised
	// tailnetDNS gives the tailnet resolver of the bridges (#286); nil: none. Set by
	// WithTailnetDNS.
	tailnetDNS func() (TailnetDNS, bool)
	// ownerGroups gives the groups of each owner for tailnet group grants (#461); nil, or a nil
	// result: group grants are not resolved. Set by WithOwnerGroups.
	ownerGroups func() map[string][]string
}

// WithOwnerGroups returns a copy that resolves tailnet group grants with the owner groups from fn.
func (c IngressConfig) WithOwnerGroups(fn func() map[string][]string) IngressConfig {
	c.ownerGroups = fn
	return c
}

// OwnerGroups are the groups of each owner now, nil when group grants are not resolved.
func (c IngressConfig) OwnerGroups() map[string][]string {
	if c.ownerGroups == nil {
		return nil
	}
	return c.ownerGroups()
}

// TailnetDNS is the tailnet resolver a bridge uses for the tailnet names (#286): node-control's DNS
// server and the names it answers, as xray domain matchers. It is pushed to the agent of a bridge
// with tailnet access.
type TailnetDNS struct {
	Server  string   `json:"server"`
	Domains []string `json:"domains"`
}

// WithTailnetDNS returns a copy that pushes the tailnet resolver from fn to bridges with tailnet
// access.
func (c IngressConfig) WithTailnetDNS(fn func() (TailnetDNS, bool)) IngressConfig {
	c.tailnetDNS = fn
	return c
}

// TailnetDNSFor gives the resolver for one bridge: only a bridge whose effective tailnet access is
// not "off" gets one. nil: none (the agent then removes any it had).
func (c IngressConfig) TailnetDNSFor(mode string) *TailnetDNS {
	if c.tailnetDNS == nil || mode == "" || mode == TailnetOff {
		return nil
	}
	d, ok := c.tailnetDNS()
	if !ok {
		return nil
	}
	return &d
}

const (
	maxIngresses     = 8
	defaultIngress   = "default"
	errMixedShapes   = "ENROLL_CONFIG: use either ingresses or the single-host keys, not both"
	ingressNamePatt  = `^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$`
	ingressTokenPatt = `^[A-Z][A-Z0-9_]{0,63}$`
)

var (
	ingressNameRe  = regexp.MustCompile(ingressNamePatt)
	ingressTokenRe = regexp.MustCompile(ingressTokenPatt)
	dnsLabelRe     = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	singleHostKeys = []string{"host", "public_key", "short_id", "sni", "port"}
)

// Single reports whether exactly one ingress is configured.
func (c IngressConfig) Single() bool { return len(c.Ingresses) == 1 }

// Link is the single-host view used for subscription URLs, one-time links and import links: the
// host is the shared link host, everything else comes from the first ingress.
func (c IngressConfig) Link() IngressCfg {
	first := c.Ingresses[0]
	return IngressCfg{Host: c.LinkHost, PublicKey: first.PublicKey, ShortID: first.ShortID,
		SNI: first.SNI, Port: first.Port, ProfileName: c.ProfileName}
}

// ParseIngressConfig reads the ENROLL_CONFIG JSON. With an "ingresses" key it is the list shape;
// without it, the old single-host shape (same validation and errors as ParseIngressCfg) becomes
// one ingress named "default". Errors name a field and an ingress, never key material.
func ParseIngressConfig(data []byte) (IngressConfig, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil || raw == nil {
		return IngressConfig{}, errors.New("ENROLL_CONFIG: must be a JSON object")
	}
	var clients []ClientChoice
	if v, ok := raw["clients"]; ok {
		var err error
		if clients, err = parseClients(v); err != nil {
			return IngressConfig{}, err
		}
	}
	list, hasList := raw["ingresses"]
	if !hasList {
		old, err := ParseIngressCfg(data)
		if err != nil {
			return IngressConfig{}, err
		}
		return IngressConfig{ProfileName: old.ProfileName, LinkHost: old.Host, Clients: clients,
			Ingresses: []Ingress{{Name: defaultIngress, Host: old.Host, PublicKey: old.PublicKey,
				ShortID: old.ShortID, SNI: old.SNI, Port: old.Port, UUIDs: uuidsBase}}}, nil
	}
	for _, k := range singleHostKeys {
		if _, ok := raw[k]; ok {
			return IngressConfig{}, errors.New(errMixedShapes)
		}
	}
	if err := rejectUnknownKeys(raw, "", newShapeTopKeys); err != nil {
		return IngressConfig{}, err
	}
	cfg := IngressConfig{ProfileName: "tunnel", Clients: clients}
	if v, ok := raw["profile_name"]; ok {
		s, ok := rawString(v)
		if !ok {
			return IngressConfig{}, errors.New("ENROLL_CONFIG: profile_name must be a non-empty string")
		}
		cfg.ProfileName = s
	}
	var items []json.RawMessage
	if err := json.Unmarshal(list, &items); err != nil || items == nil {
		return IngressConfig{}, errors.New("ENROLL_CONFIG: ingresses must be an array of objects")
	}
	if len(items) == 0 {
		return IngressConfig{}, errors.New("ENROLL_CONFIG: at least one bridge is required")
	}
	if len(items) > maxIngresses {
		return IngressConfig{}, fmt.Errorf("ENROLL_CONFIG: at most %d bridges are supported", maxIngresses)
	}
	names := map[string]bool{}
	hosts := map[string]bool{}
	for i, item := range items {
		in, err := parseIngress(i, item)
		if err != nil {
			return IngressConfig{}, err
		}
		if names[in.Name] {
			return IngressConfig{}, fmt.Errorf("ENROLL_CONFIG: bridge %s: duplicate name", in.Name)
		}
		if hosts[in.Host] {
			return IngressConfig{}, fmt.Errorf("ENROLL_CONFIG: bridge %s: duplicate host", in.Name)
		}
		names[in.Name], hosts[in.Host] = true, true
		cfg.Ingresses = append(cfg.Ingresses, in)
	}
	firstBase := ""
	for i := range cfg.Ingresses {
		in := &cfg.Ingresses[i]
		if in.UUIDs == uuidsBase {
			if firstBase != "" {
				return IngressConfig{}, fmt.Errorf("ENROLL_CONFIG: bridge %s: uuids \"base\" is already used by bridge %s (at most one bridge may use the stored credentials)", in.Name, firstBase)
			}
			firstBase = in.Name
		}
	}
	if v, ok := raw["tailnet_targets"]; ok {
		ts, err := parseTailnetTargets(v)
		if err != nil {
			return IngressConfig{}, err
		}
		cfg.Targets = ts
	}
	if v, ok := raw["urltest"]; ok {
		s, err := parseSelection(v)
		if err != nil {
			return IngressConfig{}, err
		}
		cfg.Selection = s
	}
	if v, ok := raw["link_host"]; ok {
		s, ok := rawString(v)
		if !ok || !validDNSName(s) {
			return IngressConfig{}, errors.New("ENROLL_CONFIG: link_host must be a DNS name (lowercase, no scheme, port or path)")
		}
		cfg.LinkHost = s
	} else if len(cfg.Ingresses) == 1 {
		cfg.LinkHost = cfg.Ingresses[0].Host
	} else {
		return IngressConfig{}, errors.New("ENROLL_CONFIG: link_host is required with several bridges")
	}
	return cfg, nil
}

func parseIngress(i int, item json.RawMessage) (Ingress, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(item, &raw); err != nil || raw == nil {
		return Ingress{}, fmt.Errorf("ENROLL_CONFIG: ingresses[%d] must be an object", i)
	}
	name, _ := rawString(raw["name"])
	if !ingressNameRe.MatchString(name) {
		return Ingress{}, fmt.Errorf("ENROLL_CONFIG: ingresses[%d]: name must match %s", i, ingressNamePatt)
	}
	if err := rejectUnknownKeys(raw, name, ingressKeys); err != nil {
		return Ingress{}, err
	}
	fail := func(format string, a ...any) (Ingress, error) {
		return Ingress{}, fmt.Errorf("ENROLL_CONFIG: bridge %s: %s", name, fmt.Sprintf(format, a...))
	}
	in := Ingress{Name: name, Port: 443}
	host, _ := rawString(raw["host"])
	if !validDNSName(host) {
		return fail("host must be a DNS name (lowercase, no scheme, port or path)")
	}
	in.Host = host
	var ok bool
	if in.PublicKey, ok = rawString(raw["public_key"]); !ok {
		return fail("public_key must be a non-empty string")
	}
	if in.ShortID, ok = rawString(raw["short_id"]); !ok {
		return fail("short_id must be a non-empty string")
	}
	in.SNI = host
	if v, present := raw["sni"]; present {
		if in.SNI, ok = rawString(v); !ok {
			return fail("sni must be a non-empty string")
		}
	}
	if v, present := raw["port"]; present {
		n, err := parseIntLiteral(v)
		if err != nil || n < 1 || n > 65535 {
			return fail("port must be an integer 1-65535")
		}
		in.Port = n
	}
	if v, present := raw["agent_url"]; present {
		s, _ := rawString(v)
		u, err := url.Parse(s)
		if s == "" || err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
			return fail("agent_url must be an http(s) URL with a host and no credentials")
		}
		in.AgentURL = s
	}
	if v, present := raw["token_env"]; present {
		s, _ := rawString(v)
		if !ingressTokenRe.MatchString(s) {
			return fail("token_env must match %s", ingressTokenPatt)
		}
		in.TokenEnv = s
	}
	// No implicit default: a missing value would change meaning when entries are added or removed.
	s, _ := rawString(raw["uuids"])
	if s != uuidsBase && s != uuidsDerived {
		return Ingress{}, fmt.Errorf("ENROLL_CONFIG: ingresses[%d] %s: uuids must be %q or %q", i, name, uuidsBase, uuidsDerived)
	}
	in.UUIDs = s
	if v, present := raw["node"]; present {
		if in.Node, ok = rawString(v); !ok || !validDNSName(in.Node) {
			return fail("node must be a tailnet name (lowercase letters, digits, hyphens and dots)")
		}
	}
	if v, present := raw["hy2_port"]; present {
		n, err := parseIntLiteral(v)
		if err != nil || n < 1 || n > 65535 {
			return fail("hy2_port must be an integer 1-65535")
		}
		in.Hy2Port = n
	}
	if v, present := raw["xhttp"]; present {
		x, err := parseXHTTP(v)
		if err != nil {
			return fail("%s", err.Error())
		}
		in.XHTTP = x
	}
	if v, present := raw["tailnet_access"]; present {
		if in.TailnetAccess, ok = rawString(v); !ok || !ValidTailnetMode(in.TailnetAccess) {
			return fail("tailnet_access must be \"off\", \"all\" or \"grants\"")
		}
	}
	if v, present := raw["intermittent"]; present {
		if json.Unmarshal(v, &in.Intermittent) != nil || string(v) == "null" {
			return fail("intermittent must be true or false")
		}
	}
	if v, present := raw["group"]; present {
		if in.Group, ok = rawString(v); !ok || !ingressNameRe.MatchString(in.Group) {
			return fail("group must match %s", ingressNamePatt)
		}
	}
	return in, nil
}

var (
	newShapeTopKeys = append(newShapeKeysBase, "clients", "urltest")
	ingressKeys     = []string{"name", "host", "public_key", "short_id", "sni", "port", "agent_url",
		"token_env", "uuids", "node", "intermittent", "hy2_port", "tailnet_access", "group",
		"xhttp"}
	keyNameRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,40}$`)
)

// newShapeKeysBase are the top-level keys of the list shape before the client catalog.
var newShapeKeysBase = []string{"profile_name", "link_host", "ingresses", "tailnet_targets"}

// rejectUnknownKeys fails on a key outside allowed, so a misspelt option is never silently
// ignored. The key name is echoed only when it looks like a name (never an arbitrary string).
func rejectUnknownKeys(raw map[string]json.RawMessage, ingress string, allowed []string) error {
	ok := map[string]bool{}
	for _, k := range allowed {
		ok[k] = true
	}
	var bad []string
	for k := range raw {
		if !ok[k] {
			bad = append(bad, k)
		}
	}
	if len(bad) == 0 {
		return nil
	}
	sort.Strings(bad)
	k := bad[0]
	if !keyNameRe.MatchString(k) {
		k = "(a key with an unusual name)"
	}
	if ingress == "" {
		return fmt.Errorf("ENROLL_CONFIG: unknown key %q", k)
	}
	return fmt.Errorf("ENROLL_CONFIG: bridge %s: unknown key %q", ingress, k)
}

// rawString decodes a non-empty JSON string; anything else (absent, null, number, "") is !ok.
func rawString(v json.RawMessage) (string, bool) {
	if len(v) == 0 || v[0] != '"' {
		return "", false
	}
	var s string
	if json.Unmarshal(v, &s) != nil || s == "" {
		return "", false
	}
	return s, true
}

// validDNSName accepts lowercase letters, digits, hyphens and dots only: each label 1-63 chars,
// no leading or trailing hyphen, at most 253 characters in total.
func validDNSName(s string) bool {
	if s == "" || len(s) > 253 {
		return false
	}
	for _, l := range strings.Split(s, ".") {
		if !dnsLabelRe.MatchString(l) {
			return false
		}
	}
	return true
}

// validXHTTPEnc reports whether s looks like the client half of a VLESS Encryption pair: 16-4096
// safe characters.
func validXHTTPEnc(s string) bool {
	return len(s) >= 16 && len(s) <= 4096 && xhttpEncRe.MatchString(s)
}
