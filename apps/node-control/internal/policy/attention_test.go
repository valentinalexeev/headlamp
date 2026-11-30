package policy

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/valentinalexeev/headlamp/apps/node-control/internal/core"
	"github.com/valentinalexeev/headlamp/apps/node-control/internal/headscale"
)

var _ core.AttentionSource = (*Module)(nil)

func attentionModule(t *testing.T) (*Module, *Service, *fakeAPI, *fakeClock) {
	t.Helper()
	api := newFakeAPI("old")
	svc, clk, _ := newTestService(t, api)
	m := &Module{env: core.MapEnv(map[string]string{"POLICY_ADMIN_USERS": "alice"}), store: svc.store, svc: svc}
	return m, svc, api, clk
}

func TestPolicyAttention(t *testing.T) {
	ctx := context.Background()

	t.Run("a pending change is a timed item with its apply time and deadline", func(t *testing.T) {
		m, svc, _, clk := attentionModule(t)
		id := applyOK(t, svc, "new")
		appliedAt := clk.Now()
		clk.Advance(30 * time.Second)
		items, lines, err := m.Attention(ctx, "alice@")
		if err != nil {
			t.Fatal(err)
		}
		if len(items) != 1 {
			t.Fatalf("items: %+v", items)
		}
		it := items[0]
		if it.Level != core.LevelTimed || it.Source != "policy" || it.ActionPath != "/policy" || it.ActionLabel == "" {
			t.Errorf("%+v", it)
		}
		if it.ChangeID != id || !it.AppliedAt.Equal(appliedAt) || !it.Deadline.Equal(appliedAt.Add(testRevert)) {
			t.Errorf("change %d applied %v deadline %v: %+v", id, appliedAt, appliedAt.Add(testRevert), it)
		}
		if !strings.Contains(it.Title, "#") || !strings.Contains(it.Detail, "Reverts by itself") {
			t.Errorf("copy: %q / %q", it.Title, it.Detail)
		}
		// The reason says what is being confirmed against the clock. Only POLICY_ADMIN_USERS see this item, and they
		// see the same text on the Policy and Activity pages.
		if !strings.HasPrefix(it.Detail, "edit. ") {
			t.Errorf("the item must name the change: %q", it.Detail)
		}
		if len(lines) != 1 || lines[0].Name != "Policy" || lines[0].Path != "/policy" || lines[0].State != "waiting" {
			t.Errorf("lines: %+v", lines)
		}
	})

	t.Run("an overdue change whose revert keeps failing is critical", func(t *testing.T) {
		m, svc, api, clk := attentionModule(t)
		applyOK(t, svc, "new")
		api.fail(errors.New("headscale is down"))
		clk.Advance(testRevert + time.Second)
		svc.checkRevert(ctx)
		items, lines, err := m.Attention(ctx, "alice@")
		if err != nil {
			t.Fatal(err)
		}
		if len(items) != 1 || items[0].Level != core.LevelCritical || items[0].ActionPath != "/policy" {
			t.Fatalf("items: %+v", items)
		}
		if !strings.Contains(items[0].Title, "neither confirmed nor reverted") {
			t.Errorf("title %q", items[0].Title)
		}
		if len(lines) != 1 || lines[0].State != "critical" {
			t.Errorf("lines: %+v", lines)
		}
	})

	t.Run("an overdue change not yet tried again is still timed", func(t *testing.T) {
		m, svc, _, clk := attentionModule(t)
		applyOK(t, svc, "new")
		clk.Advance(testRevert + time.Second)
		items, _, err := m.Attention(ctx, "alice@")
		if err != nil || len(items) != 1 || items[0].Level != core.LevelTimed {
			t.Fatalf("%+v %v", items, err)
		}
	})

	t.Run("a confirmed change leaves no item and an ok line", func(t *testing.T) {
		m, svc, _, _ := attentionModule(t)
		id := applyOK(t, svc, "new")
		if err := svc.Confirm(ctx, "alice", id); err != nil {
			t.Fatal(err)
		}
		items, lines, err := m.Attention(ctx, "alice@")
		if err != nil || len(items) != 0 {
			t.Fatalf("%+v %v", items, err)
		}
		if len(lines) != 1 || lines[0].State != "ok" || !strings.Contains(lines[0].Summary, "confirmed") {
			t.Errorf("lines: %+v", lines)
		}
	})

	t.Run("a caller outside POLICY_ADMIN_USERS sees nothing", func(t *testing.T) {
		m, svc, _, _ := attentionModule(t)
		applyOK(t, svc, "new")
		for _, login := range []string{"bob@", ""} {
			items, lines, err := m.Attention(ctx, login)
			if !errors.Is(err, core.ErrNotVisible) || len(items) != 0 || len(lines) != 0 {
				t.Errorf("login %q: %+v %+v %v", login, items, lines, err)
			}
		}
	})

	t.Run("an inactive console reports nothing at all", func(t *testing.T) {
		m := &Module{env: core.MapEnv(nil)}
		items, lines, err := m.Attention(ctx, "alice@")
		if err != nil || len(items) != 0 || len(lines) != 0 {
			t.Fatalf("%+v %+v %v", items, lines, err)
		}
	})

	t.Run("an unreadable store is an error, not a calm answer", func(t *testing.T) {
		m, svc, _, _ := attentionModule(t)
		svc.store.Close()
		if _, _, err := m.Attention(ctx, "alice@"); err == nil {
			t.Fatal("want an error")
		}
	})
}

var _ core.ActivitySource = (*Module)(nil)

func TestPolicyActivity(t *testing.T) {
	ctx := context.Background()
	byAction := func(got []core.ActivityEntry, action string) []core.ActivityEntry {
		var out []core.ActivityEntry
		for _, e := range got {
			if e.Action == action {
				out = append(out, e)
			}
		}
		return out
	}

	t.Run("applied, confirmed and reverted changes carry the recorded actor and time", func(t *testing.T) {
		m, svc, _, clk := attentionModule(t)
		kept := applyOK(t, svc, "kept")
		clk.Advance(time.Minute)
		if err := svc.Confirm(ctx, "alice@", kept); err != nil {
			t.Fatal(err)
		}
		confirmedAt := clk.Now()
		clk.Advance(time.Minute)
		lost := applyOK(t, svc, "lost")
		clk.Advance(testRevert + time.Second)
		svc.checkRevert(ctx)
		revertedAt := clk.Now()

		got, err := m.Activity(ctx, "alice@", 20)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range got {
			if e.Source != "Policy" || e.At.IsZero() || e.Actor == "" {
				t.Errorf("%+v", e)
			}
		}
		applied := byAction(got, "change.applied")
		if len(applied) != 2 || !strings.HasPrefix(applied[0].Detail, fmt.Sprint(lost)) || !strings.HasPrefix(applied[1].Detail, fmt.Sprint(kept)) {
			t.Fatalf("applied, newest first: %+v", applied)
		}
		if c := byAction(got, "change.confirmed"); len(c) != 1 || c[0].Actor != "alice@" || c[0].Detail != fmt.Sprint(kept) || !c[0].At.Equal(confirmedAt) {
			t.Errorf("confirmed: %+v", c)
		}
		if r := byAction(got, "change.reverted"); len(r) != 1 || r[0].Actor != "system" || r[0].Detail != fmt.Sprint(lost) || !r[0].At.Equal(revertedAt) {
			t.Errorf("reverted: %+v", r)
		}
		if strings.Contains(fmt.Sprint(got), "lost\n") {
			t.Error("the policy text must not appear")
		}
	})

	t.Run("a revert on request stays the operator's after the deadline passes, at the same time", func(t *testing.T) {
		m, svc, _, clk := attentionModule(t)
		id := applyOK(t, svc, "new")
		clk.Advance(10 * time.Second)
		if err := svc.RevertPending(ctx, "alice@", id); err != nil {
			t.Fatal(err)
		}
		at := clk.Now()
		read := func() core.ActivityEntry {
			got, err := m.Activity(ctx, "alice@", 20)
			if err != nil {
				t.Fatal(err)
			}
			r := byAction(got, "change.reverted_on_request")
			if len(r) != 1 || len(byAction(got, "change.reverted")) != 0 {
				t.Fatalf("%+v", got)
			}
			return r[0]
		}
		before := read()
		clk.Advance(testRevert + time.Hour)
		after := read()
		for _, e := range []core.ActivityEntry{before, after} {
			if e.Actor != "alice@" || e.Detail != fmt.Sprint(id) || !e.At.Equal(at) {
				t.Errorf("%+v, want actor alice@ at %v", e, at)
			}
		}
	})

	t.Run("a reverted change from before outcomes were recorded reads as a plain revert, never timed now", func(t *testing.T) {
		m, svc, _, clk := attentionModule(t)
		id := applyOK(t, svc, "old")
		deadline := clk.Now().Add(testRevert)
		clk.Advance(5 * time.Second)
		if err := svc.RevertPending(ctx, "bob@", id); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.store.db.Exec("DELETE FROM outcomes"); err != nil { // as if it ended before the table existed
			t.Fatal(err)
		}
		applied := clk.Now().Add(-5 * time.Second)
		for _, tc := range []struct {
			advance time.Duration
			want    time.Time
		}{{0, applied}, {3 * time.Hour, deadline}} { // a deadline still ahead is no time for something that has happened
			clk.Advance(tc.advance)
			got, err := m.Activity(ctx, "alice@", 20)
			if err != nil {
				t.Fatal(err)
			}
			r := byAction(got, "change.reverted_earlier")
			if len(r) != 1 || r[0].Actor != "" || r[0].Detail != fmt.Sprint(id) || !r[0].At.Equal(tc.want) {
				t.Fatalf("%+v, want no actor, since nothing records who, at %v", got, tc.want)
			}
			if len(byAction(got, "change.confirmed")) != 0 {
				t.Errorf("%+v", got)
			}
		}
	})

	t.Run("reading fewer changes never hides a newer entry", func(t *testing.T) {
		m, svc, _, clk := attentionModule(t)
		for _, text := range []string{"a", "b", "c", "d"} {
			id := applyOK(t, svc, text)
			clk.Advance(time.Minute)
			if err := svc.RevertPending(ctx, "bob@", id); err != nil {
				t.Fatal(err)
			}
			clk.Advance(time.Minute)
		}
		newest := func(limit int) []core.ActivityEntry {
			got, err := m.Activity(ctx, "alice@", limit)
			if err != nil {
				t.Fatal(err)
			}
			sort.SliceStable(got, func(a, b int) bool { return got[a].At.After(got[b].At) })
			return got[:limit] // what the console cuts it to
		}
		all := newest(8)
		for limit := 1; limit <= 4; limit++ {
			if got := newest(limit); !reflect.DeepEqual(got, all[:limit]) {
				t.Errorf("limit %d: %+v, want %+v", limit, got, all[:limit])
			}
		}
	})

	t.Run("a caller outside POLICY_ADMIN_USERS sees nothing", func(t *testing.T) {
		m, svc, _, _ := attentionModule(t)
		applyOK(t, svc, "new")
		got, err := m.Activity(ctx, "bob@", 20)
		if !errors.Is(err, core.ErrNotVisible) || len(got) != 0 {
			t.Fatalf("%+v %v", got, err)
		}
	})

	t.Run("an inactive module reports nothing", func(t *testing.T) {
		off := &Module{env: core.MapEnv(nil)}
		got, err := off.Activity(ctx, "alice@", 20)
		if err != nil || got != nil || off.HasActivity() {
			t.Fatalf("%+v %v", got, err)
		}
	})
}

// Times are whole seconds, so a change that ended within the second it was applied ties with its own application.
// Sorted newest first by a stable sort, the outcome must still come first.
func TestPolicyActivityOutcomeBeforeItsApplyInTheSameSecond(t *testing.T) {
	m, svc, _, clk := attentionModule(t)
	st := svc.store
	id, err := st.Begin("alice", "r", "a", "b", clk.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RecordOutcome(id, RecordRevertedOnRequest, "alice"); err != nil {
		t.Fatal(err)
	}
	if err := st.MarkReverted(id, true); err != nil {
		t.Fatal(err)
	}
	got, err := m.Activity(context.Background(), "alice", 20)
	if err != nil || len(got) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	if got[0].Action != "change.reverted_on_request" || got[1].Action != "change.applied" {
		t.Fatalf("newest first: %+v", got)
	}
}

// nodesAPI is a headscale client that can also list nodes and users, for the unmatched-selector items (#432).
type nodesAPI struct {
	*fakeAPI
	nodes   []headscale.Node
	users   []headscale.User
	listErr error
}

func (n *nodesAPI) ListNodes(context.Context) ([]headscale.Node, error) { return n.nodes, n.listErr }
func (n *nodesAPI) ListUsers(context.Context) ([]headscale.User, error) { return n.users, n.listErr }

const unmatchedPolicy = `{
  "groups": {"group:ops": ["alice@"]},
  "tagOwners": {"tag:web": ["group:ops"]},
  "acls": [{"action": "accept", "src": ["group:ops"], "dst": ["tag:web:443"]}]
}`

func unmatchedModule(t *testing.T) (*Module, *Service, *nodesAPI) {
	t.Helper()
	api := &nodesAPI{fakeAPI: newFakeAPI(unmatchedPolicy),
		users: []headscale.User{{ID: 1, Name: "alice"}},
		nodes: []headscale.Node{{ID: 1, GivenName: "laptop", UserID: 1}}}
	svc, _, _ := newTestService(t, api)
	return &Module{env: core.MapEnv(map[string]string{"POLICY_ADMIN_USERS": "alice"}), store: svc.store, svc: svc}, svc, api
}

func TestPolicyAttentionUnmatchedSelectors(t *testing.T) {
	ctx := context.Background()

	t.Run("a tag that no node has is one info item that links to the map", func(t *testing.T) {
		m, _, _ := unmatchedModule(t)
		items, lines, err := m.Attention(ctx, "alice@")
		if err != nil {
			t.Fatal(err)
		}
		if len(items) != 1 {
			t.Fatalf("want one item for tag:web: %+v", items)
		}
		it := items[0]
		if it.ID != "policy-unmatched-tag:web" || it.Level != core.LevelInfo || it.Source != "policy" ||
			it.ActionPath != "/policy/map?select=tag%3Aweb" || it.ActionLabel == "" || !strings.Contains(it.Title, "tag:web") {
			t.Errorf("%+v", it)
		}
		if len(lines) != 1 || lines[0].State != "ok" {
			t.Errorf("an info item leaves the line ok: %+v", lines)
		}
	})

	t.Run("the item goes away when a node gets the tag", func(t *testing.T) {
		m, _, api := unmatchedModule(t)
		api.nodes = append(api.nodes, headscale.Node{ID: 2, GivenName: "web1", UserID: 1, Tags: []string{"tag:web"}})
		items, _, err := m.Attention(ctx, "alice@")
		if err != nil || len(items) != 0 {
			t.Fatalf("%+v %v", items, err)
		}
	})

	t.Run("a tagged node does not count for its user", func(t *testing.T) {
		m, _, api := unmatchedModule(t)
		api.nodes = []headscale.Node{{ID: 2, GivenName: "web1", UserID: 1, Tags: []string{"tag:web"}}}
		items, _, err := m.Attention(ctx, "alice@")
		if err != nil || len(items) != 1 || items[0].ID != "policy-unmatched-group:ops" {
			t.Fatalf("want only group:ops: %+v %v", items, err)
		}
	})

	t.Run("the items follow a pending change", func(t *testing.T) {
		m, svc, _ := unmatchedModule(t)
		_, upd, err := svc.Current(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err = svc.Apply(ctx, "alice", unmatchedPolicy+"\n", upd, "edit"); err != nil {
			t.Fatal(err)
		}
		items, _, err := m.Attention(ctx, "alice@")
		if err != nil || len(items) != 2 || items[0].Level != core.LevelTimed || items[1].Level != core.LevelInfo {
			t.Fatalf("%+v %v", items, err)
		}
	})

	t.Run("a failed node list is an unknown line, not a calm answer", func(t *testing.T) {
		m, _, api := unmatchedModule(t)
		api.listErr = errors.New("headscale is down")
		items, lines, err := m.Attention(ctx, "alice@")
		if err != nil || len(items) != 0 || len(lines) != 1 || lines[0].State != "unknown" {
			t.Fatalf("%+v %+v %v", items, lines, err)
		}
	})

	t.Run("a caller outside POLICY_ADMIN_USERS sees nothing", func(t *testing.T) {
		m, _, _ := unmatchedModule(t)
		if items, _, err := m.Attention(ctx, "bob@"); !errors.Is(err, core.ErrNotVisible) || len(items) != 0 {
			t.Fatalf("%+v %v", items, err)
		}
	})
}
