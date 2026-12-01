package tailnet

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/valentinalexeev/headlamp/apps/node-control/internal/core"
	"github.com/valentinalexeev/headlamp/apps/node-control/internal/headscale"
)

var expNow = time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)

func expiryModule(nodes []headscale.Node, keys []headscale.PreAuthKey, infra ...string) *module {
	lister := func(context.Context) ([]headscale.PreAuthKey, error) { return keys, nil }
	m := New(fakeSrc{nodes: nodes}, nil,
		WithExpiryWarnings(lister, infra, DefaultRecoveryKeyTags)).(*module)
	m.now = func() time.Time { return expNow }
	return m
}

func itemsOf(t *testing.T, m *module) []core.AttentionItem {
	t.Helper()
	items, lines, err := m.Attention(context.Background(), "alice@")
	if err != nil || len(lines) != 0 {
		t.Fatalf("err %v, lines %+v", err, lines)
	}
	return items
}

func days(n int) time.Duration { return time.Duration(n) * 24 * time.Hour }

func TestNodeExpiryItems(t *testing.T) {
	for _, tc := range []struct {
		name      string
		node      headscale.Node
		infra     []string
		wantTitle string // empty: no item
		wantLevel core.AttentionLevel
	}{
		{"no expiry", headscale.Node{ID: 1, GivenName: "laptop"}, nil, "", ""},
		{"personal, far away", headscale.Node{ID: 1, GivenName: "laptop", Expiry: expNow.Add(days(90))},
			nil, "", ""},
		{"personal, 14 days", headscale.Node{ID: 1, GivenName: "laptop", Expiry: expNow.Add(days(14))},
			nil, "The node laptop expires in 14 days", core.LevelInfo},
		{"personal, expired", headscale.Node{ID: 1, GivenName: "laptop", Expiry: expNow.Add(-time.Hour)},
			nil, "The node laptop has expired", core.LevelInfo},
		{"tagged, 3 days", headscale.Node{ID: 2, GivenName: "exit-a", Tags: []string{"tag:exit"},
			Expiry: expNow.Add(days(3) + time.Hour)}, nil, "The node exit-a expires in 3 days", core.LevelWaiting},
		{"tagged, today", headscale.Node{ID: 2, GivenName: "exit-a", Tags: []string{"tag:exit"},
			Expiry: expNow.Add(time.Hour)}, nil, "The node exit-a expires today", core.LevelWaiting},
		{"untagged with routes, far away", headscale.Node{ID: 3, GivenName: "router",
			AvailableRoutes: []string{"0.0.0.0/0"}, Expiry: expNow.Add(days(180))},
			nil, "The infrastructure node router has an expiry date", core.LevelWaiting},
		{"untagged named infra, far away", headscale.Node{ID: 4, GivenName: "guard", Expiry: expNow.Add(days(180))},
			[]string{"guard"}, "The infrastructure node guard has an expiry date", core.LevelWaiting},
		{"untagged infra, expired", headscale.Node{ID: 4, GivenName: "guard", Expiry: expNow.Add(-days(1))},
			[]string{"guard"}, "The node guard has expired", core.LevelWaiting},
		{"untagged infra, no expiry", headscale.Node{ID: 4, GivenName: "guard",
			AvailableRoutes: []string{"10.0.0.0/8"}}, []string{"guard"}, "", ""},
		{"tagged with routes, far away", headscale.Node{ID: 5, GivenName: "exit-b", Tags: []string{"tag:exit"},
			AvailableRoutes: []string{"0.0.0.0/0"}, Expiry: expNow.Add(days(180))}, nil, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			items := itemsOf(t, expiryModule([]headscale.Node{tc.node}, nil, tc.infra...))
			if tc.wantTitle == "" {
				if len(items) != 0 {
					t.Fatalf("want no item, got %+v", items)
				}
				return
			}
			if len(items) != 1 {
				t.Fatalf("want one item, got %+v", items)
			}
			it := items[0]
			if it.Title != tc.wantTitle || it.Level != tc.wantLevel || it.Source != "tailnet" ||
				!strings.HasPrefix(it.ID, "tailnet-node-expiry:") || it.AckKey == "" || it.Detail == "" {
				t.Fatalf("got %+v", it)
			}
		})
	}
}

func TestNodeExpiryAckKeyFollowsTheDate(t *testing.T) {
	n := headscale.Node{ID: 1, GivenName: "laptop", Expiry: expNow.Add(days(5))}
	a := itemsOf(t, expiryModule([]headscale.Node{n}, nil))[0].AckKey
	n.Expiry = n.Expiry.Add(days(1))
	b := itemsOf(t, expiryModule([]headscale.Node{n}, nil))[0].AckKey
	if a == b {
		t.Fatalf("a new expiry date must end the acknowledgement: %q", a)
	}
}

func TestNodeExpiryItemsAreCapped(t *testing.T) {
	var nodes []headscale.Node
	for i := range 30 {
		nodes = append(nodes, headscale.Node{ID: uint64(i + 1), GivenName: "d", Expiry: expNow.Add(-time.Hour)})
	}
	if got := len(itemsOf(t, expiryModule(nodes, nil))); got != nodeItemsMax {
		t.Fatalf("got %d items", got)
	}
}

func TestRecoveryKeyItems(t *testing.T) {
	key := func(id uint64, tag string, exp time.Time) headscale.PreAuthKey {
		return headscale.PreAuthKey{ID: id, Reusable: true, ACLTags: []string{tag}, Expiration: exp}
	}
	for _, tc := range []struct {
		name string
		keys []headscale.PreAuthKey
		want []string
	}{
		{"none", nil, nil},
		{"far away", []headscale.PreAuthKey{key(1, "tag:exit", expNow.Add(days(60)))}, nil},
		{"10 days", []headscale.PreAuthKey{key(1, "tag:exit", expNow.Add(days(10)+time.Hour))},
			[]string{"The recovery key for tag:exit expires in 10 days"}},
		{"expired", []headscale.PreAuthKey{key(1, "tag:tailguard", expNow.Add(-time.Hour))},
			[]string{"The recovery key for tag:tailguard has expired"}},
		{"replaced by a rotation", []headscale.PreAuthKey{
			key(1, "tag:exit", expNow.Add(-days(3))), key(2, "tag:exit", expNow.Add(days(90)))}, nil},
		{"never expires", []headscale.PreAuthKey{key(1, "tag:exit", time.Time{})}, nil},
		{"one-time key", []headscale.PreAuthKey{{ID: 1, ACLTags: []string{"tag:exit"},
			Expiration: expNow.Add(-time.Hour)}}, nil},
		{"ephemeral key", []headscale.PreAuthKey{{ID: 1, Reusable: true, Ephemeral: true,
			ACLTags: []string{"tag:exit"}, Expiration: expNow.Add(-time.Hour)}}, nil},
		{"other tag", []headscale.PreAuthKey{key(1, "tag:web", expNow.Add(-time.Hour))}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			items := itemsOf(t, expiryModule(nil, tc.keys))
			var got []string
			for _, it := range items {
				if it.Level != core.LevelWaiting || !strings.HasPrefix(it.ID, "tailnet-recovery-key:") {
					t.Fatalf("item %+v", it)
				}
				got = append(got, it.Title)
			}
			if strings.Join(got, "|") != strings.Join(tc.want, "|") {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestExpiryWarningsFailedReadsRaiseNothing(t *testing.T) {
	keys := func(context.Context) ([]headscale.PreAuthKey, error) { return nil, errors.New("down") }
	m := New(fakeSrc{err: errors.New("down")}, nil, WithExpiryWarnings(keys, nil, DefaultRecoveryKeyTags)).(*module)
	m.now = func() time.Time { return expNow }
	if items := itemsOf(t, m); len(items) != 0 {
		t.Fatalf("got %+v", items)
	}
}

func TestExpiryWarningsFollowTheKeyViewers(t *testing.T) {
	n := headscale.Node{ID: 1, GivenName: "laptop", Expiry: expNow.Add(-time.Hour)}
	m := New(fakeSrc{nodes: []headscale.Node{n}}, nil, WithExpiryWarnings(nil, nil, nil),
		WithKeyViewers(func(l string) bool { return l == "admin@" })).(*module)
	m.now = func() time.Time { return expNow }
	if _, _, err := m.Attention(context.Background(), "bob@"); !errors.Is(err, core.ErrNotVisible) {
		t.Fatalf("want ErrNotVisible, got %v", err)
	}
	if items, _, _ := m.Attention(context.Background(), "admin@"); len(items) != 1 {
		t.Fatalf("got %+v", items)
	}
}

func TestRecoveryKeyTags(t *testing.T) {
	if got := RecoveryKeyTags(""); strings.Join(got, ",") != "tag:exit,tag:tailguard" {
		t.Fatalf("default: %q", got)
	}
	if got := RecoveryKeyTags(" off "); got != nil {
		t.Fatalf("off: %q", got)
	}
	if got := RecoveryKeyTags("tag:a, ,tag:b"); strings.Join(got, ",") != "tag:a,tag:b" {
		t.Fatalf("list: %q", got)
	}
}

func TestNodeExpiryParsing(t *testing.T) {
	for _, tc := range []struct {
		json string
		zero bool
	}{
		{`{"id":"1"}`, true},
		{`{"id":"1","expiry":null}`, true},
		{`{"id":"1","expiry":"0001-01-01T00:00:00Z"}`, true},
		{`{"id":"1","expiry":"2026-11-14T12:00:00Z"}`, false},
	} {
		var n headscale.Node
		if err := json.Unmarshal([]byte(tc.json), &n); err != nil {
			t.Fatal(err)
		}
		if n.Expiry.IsZero() != tc.zero {
			t.Fatalf("%s: expiry %v", tc.json, n.Expiry)
		}
	}
}
