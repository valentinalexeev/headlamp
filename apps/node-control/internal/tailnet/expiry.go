package tailnet

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/valentinalexeev/headlamp/apps/node-control/internal/core"
	"github.com/valentinalexeev/headlamp/apps/node-control/internal/headscale"
)

const (
	day = 24 * time.Hour
	// expiryWarn is how long before a node or a recovery key expires the module warns (#400).
	expiryWarn = 14 * day
	// nodeItemsMax caps the node expiry items, so that many expired personal devices do not flood
	// Overview.
	nodeItemsMax = 20
)

// DefaultRecoveryKeyTags are the tags whose reusable pre-auth key a site keeps for recovery.
var DefaultRecoveryKeyTags = []string{"tag:exit", "tag:tailguard"}

// KeyLister lists the pre-auth keys of headscale. The keys carry no secret.
type KeyLister func(ctx context.Context) ([]headscale.PreAuthKey, error)

type expiryConf struct {
	keys         KeyLister
	infraNames   map[string]bool
	recoveryTags []string
	keysRead     core.SharedRead[[]headscale.PreAuthKey]
	keysAt       time.Time
	keysV        []headscale.PreAuthKey
	keysErr      error
	keysSet      bool
}

// WithExpiryWarnings turns on the expiry warnings (#400): nodes that expire in 14 days or less,
// untagged infrastructure nodes with an expiry date, and recovery keys that expire in 14 days or
// less. infraNames are node names that count as infrastructure besides the nodes that advertise
// routes. recoveryTags are the tags of the recovery keys. Empty recoveryTags or a nil keys turn
// the key warning off.
func WithExpiryWarnings(keys KeyLister, infraNames, recoveryTags []string) Option {
	return func(m *module) {
		c := &expiryConf{keys: keys, infraNames: map[string]bool{}, recoveryTags: recoveryTags}
		for _, n := range infraNames {
			c.infraNames[n] = true
		}
		m.exp = c
	}
}

// ParseList splits a comma-separated setting and drops blanks.
func ParseList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// RecoveryKeyTags reads TAILNET_RECOVERY_KEY_TAGS: unset gives the defaults, "off" gives none.
func RecoveryKeyTags(s string) []string {
	switch strings.TrimSpace(s) {
	case "":
		return DefaultRecoveryKeyTags
	case "off":
		return nil
	}
	return ParseList(s)
}

// expiryItems returns the node and recovery key items. A read that fails gives no items for its
// part: a failed read must not look like a problem with the tailnet.
func (m *module) expiryItems(ctx context.Context) []core.AttentionItem {
	if m.exp == nil {
		return nil
	}
	var out []core.AttentionItem
	nodes, err := m.src.Nodes(ctx)
	if err != nil {
		slog.Warn("tailnet expiry warnings cannot read the nodes", "cause", err.Error())
	} else {
		out = append(out, m.nodeItems(nodes)...)
	}
	if m.exp.keys != nil && len(m.exp.recoveryTags) > 0 {
		keys, err := m.readKeys(ctx)
		if err != nil {
			slog.Warn("tailnet expiry warnings cannot read the pre-auth keys", "cause", err.Error())
		} else {
			out = append(out, m.keyItems(keys)...)
		}
	}
	return out
}

// infrastructure reports whether an untagged node does a job that no person logs in again for.
func (m *module) infrastructure(n headscale.Node) bool {
	return len(n.AvailableRoutes) > 0 || len(n.ApprovedRoutes) > 0 ||
		m.exp.infraNames[n.GivenName] || m.exp.infraNames[n.Name]
}

// nodeItems returns the node items, the nearest expiry first.
func (m *module) nodeItems(nodes []headscale.Node) []core.AttentionItem {
	sorted := slices.Clone(nodes)
	sort.SliceStable(sorted, func(i, j int) bool {
		return sorted[i].Expiry.Before(sorted[j].Expiry)
	})
	var out []core.AttentionItem
	for _, n := range sorted {
		if len(out) == nodeItemsMax {
			break
		}
		if it, ok := m.nodeItem(n); ok {
			out = append(out, it)
		}
	}
	return out
}

func (m *module) nodeItem(n headscale.Node) (core.AttentionItem, bool) {
	if n.Expiry.IsZero() {
		return core.AttentionItem{}, false
	}
	name := n.GivenName
	if name == "" {
		name = n.Name
	}
	infra := len(n.Tags) == 0 && m.infrastructure(n)
	left := n.Expiry.Sub(m.now())
	it := core.AttentionItem{
		ID:     fmt.Sprintf("tailnet-node-expiry:%d", n.ID),
		Source: "tailnet", Level: core.LevelInfo,
		Since: n.Expiry.Add(-expiryWarn),
	}
	var state string
	switch {
	case left <= 0:
		it.Title, state = fmt.Sprintf("The node %s has expired", name), "expired"
	case left <= expiryWarn:
		it.Title, state = fmt.Sprintf("The node %s expires %s", name, inDays(left)), "expiring"
	case infra:
		it.Title = fmt.Sprintf("The infrastructure node %s has an expiry date", name)
		state, it.Since = "dated", time.Time{}
	default:
		return core.AttentionItem{}, false
	}
	it.AckKey = it.ID + "|" + state + "|" + n.Expiry.Format(time.RFC3339)
	switch {
	case infra:
		it.Level = core.LevelWaiting
		it.Detail = "No person logs this node in again. Register it with a tagged pre-auth key, " +
			"because tagged nodes never expire."
	case len(n.Tags) > 0:
		it.Level = core.LevelWaiting
		it.Detail = "When it expires, the node goes off the tailnet. " +
			"Register it again before that date."
	default:
		it.Detail = "When it expires, the node goes off the tailnet until its user logs in again."
	}
	return it, true
}

// keyItems warns about the newest reusable, non-ephemeral key of each recovery tag. An older key
// that a rotation replaced does not count.
func (m *module) keyItems(keys []headscale.PreAuthKey) []core.AttentionItem {
	var out []core.AttentionItem
	for _, tag := range m.exp.recoveryTags {
		k := newestRecoveryKey(keys, tag)
		if k == nil || k.Expiration.Year() <= 1 {
			continue
		}
		left := k.Expiration.Sub(m.now())
		if left > expiryWarn {
			continue
		}
		it := core.AttentionItem{
			ID:     "tailnet-recovery-key:" + tag,
			Source: "tailnet", Level: core.LevelWaiting,
			Detail: "A node with this tag cannot register again with it. Make a new reusable key " +
				"for the tag and put it where the site keeps it.",
			Since: k.Expiration.Add(-expiryWarn),
		}
		state := "expiring"
		if left <= 0 {
			state = "expired"
			it.Title = fmt.Sprintf("The recovery key for %s has expired", tag)
		} else {
			it.Title = fmt.Sprintf("The recovery key for %s expires %s", tag, inDays(left))
		}
		it.AckKey = fmt.Sprintf("%s|%s|%d", it.ID, state, k.ID)
		out = append(out, it)
	}
	return out
}

func newestRecoveryKey(keys []headscale.PreAuthKey, tag string) *headscale.PreAuthKey {
	var newest *headscale.PreAuthKey
	for i := range keys {
		k := &keys[i]
		if !k.Reusable || k.Ephemeral || !slices.Contains(k.ACLTags, tag) {
			continue
		}
		if newest == nil || k.ID > newest.ID {
			newest = k
		}
	}
	return newest
}

func inDays(left time.Duration) string {
	days := int(left / day)
	if days == 0 {
		return "today"
	}
	return fmt.Sprintf("in %d %s", days, plural(days, "day", "days"))
}

// readKeys reads the pre-auth keys, cached as the API key expiry is.
func (m *module) readKeys(ctx context.Context) ([]headscale.PreAuthKey, error) {
	c := m.exp
	m.mu.Lock()
	ttl := expiryTTL
	if c.keysErr != nil {
		ttl = failedTTL
	}
	if c.keysSet && m.now().Sub(c.keysAt) < ttl {
		v, err := c.keysV, c.keysErr
		m.mu.Unlock()
		return v, err
	}
	m.mu.Unlock()
	return c.keysRead.Do(ctx, "", func(cx context.Context) ([]headscale.PreAuthKey, error) {
		v, err := c.keys(cx)
		m.mu.Lock()
		c.keysAt, c.keysSet, c.keysV, c.keysErr = m.now(), true, v, err
		m.mu.Unlock()
		return v, err
	})
}
