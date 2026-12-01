package tailguard

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite" // the SQLite driver
)

// Node states. A node is pending from its first pull until an operator approves the public key of
// its WireGuard
// server. When it reports another key, it is pending again (KeyChanged tells the two cases apart).
const (
	NodePending  = "pending"
	NodeApproved = "approved"
)

// Peer key kinds (#393 decision 2): derived from ENROLL_SECRET_KEY (the default), or a public key
// that the
// client made itself.
const (
	KindDerived = "derived"
	KindClient  = "client"
)

// Node is one tailguard node, as known from its pulls and its approval.
type Node struct {
	Name        string    `json:"name"`
	State       string    `json:"state"`
	ReportedKey string    `json:"reported_key"`           // server public key of the last pull
	ApprovedKey string    `json:"approved_key,omitempty"` // server public key the operator approved
	Endpoint    string    `json:"endpoint,omitempty"`     // host:port that clients connect to
	Network     string    `json:"network,omitempty"`      // CIDR that client addresses come from
	DNS         string    `json:"dns,omitempty"`          // optional DNS server for clients
	FirstSeen   time.Time `json:"first_seen"`
	LastPull    time.Time `json:"last_pull"`
	Report      Report    `json:"report"`
}

// KeyChanged reports whether the node is pending because it reported another key than the approved
// one.
func (n Node) KeyChanged() bool {
	return n.State == NodePending && n.ApprovedKey != "" && n.ApprovedKey != n.ReportedKey
}

// Peer is one WireGuard client of one node. No private key is stored: a derived key is computed
// again from
// ENROLL_SECRET_KEY, the node, the peer id and the epoch.
type Peer struct {
	ID        string    `json:"id"`
	Node      string    `json:"node"`
	Name      string    `json:"name"`
	Owner     string    `json:"owner"`
	Kind      string    `json:"kind"`
	PublicKey string    `json:"public_key"`
	Epoch     int       `json:"epoch"`
	Address   string    `json:"address"` // one address with its prefix, for example 10.0.0.2/32
	Created   time.Time `json:"created"`
	Expires   time.Time `json:"expires"`
	Revoked   time.Time `json:"revoked,omitzero"`
}

// Active reports whether the peer belongs in the peer set of its node at t.
func (p Peer) Active(t time.Time) bool { return p.Revoked.IsZero() && t.Before(p.Expires) }

// Report is the status a node sends with each pull. Its strings are data from another node: they
// are shown
// escaped and never put into an attention title.
type Report struct {
	ExitNode string          `json:"exit_node"`
	Egress   EgressReport    `json:"egress"`
	Peers    []PeerHandshake `json:"peers"`
	Version  string          `json:"version,omitempty"`
}

// EgressReport is the last egress check of the node through its exit node.
type EgressReport struct {
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
	Checked int64  `json:"checked"`
}

// PeerHandshake is the last handshake of one peer, in Unix seconds (0: never).
type PeerHandshake struct {
	PublicKey     string `json:"public_key"`
	LastHandshake int64  `json:"last_handshake"`
}

// ErrNotFound is returned for an unknown node or peer.
var ErrNotFound = errors.New("not found")

const schema = `
CREATE TABLE IF NOT EXISTS nodes (
  name TEXT PRIMARY KEY,
  state TEXT NOT NULL,
  reported_key TEXT NOT NULL,
  approved_key TEXT NOT NULL DEFAULT '',
  endpoint TEXT NOT NULL DEFAULT '',
  network TEXT NOT NULL DEFAULT '',
  dns TEXT NOT NULL DEFAULT '',
  first_seen INTEGER NOT NULL,
  last_pull INTEGER NOT NULL,
  report TEXT NOT NULL DEFAULT '{}'
);
CREATE TABLE IF NOT EXISTS peers (
  id TEXT PRIMARY KEY,
  node TEXT NOT NULL,
  name TEXT NOT NULL,
  owner TEXT NOT NULL,
  kind TEXT NOT NULL,
  public_key TEXT NOT NULL,
  epoch INTEGER NOT NULL,
  address TEXT NOT NULL,
  created INTEGER NOT NULL,
  expires INTEGER NOT NULL,
  revoked INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS peers_node ON peers(node);
`

// Store keeps nodes and peers in a SQLite file (TAILGUARD_DB). The file holds no private key, but
// it holds the
// names and owners of devices: treat it as confidential.
type Store struct{ db *sql.DB }

// OpenStore opens (creating when needed) the store at path.
func OpenStore(ctx context.Context, path string) (*Store, error) {
	esc := strings.NewReplacer("%", "%25", "?", "%3F", "#", "%23").Replace(path)
	db, err := sql.Open("sqlite", "file:"+esc+"?_pragma=busy_timeout(30000)&_txlock=immediate")
	if err != nil {
		return nil, fmt.Errorf("open tailguard db: %w", err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("open tailguard db: %w", err)
	}
	return &Store{db: db}, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

func unix(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

func fromUnix(v int64) time.Time {
	if v == 0 {
		return time.Time{}
	}
	return time.Unix(v, 0).UTC()
}

const nodeCols = `name, state, reported_key, approved_key, endpoint, network, dns, ` +
	`first_seen, last_pull, report`

func scanNode(sc interface{ Scan(...any) error }) (Node, error) {
	var n Node
	var first, last int64
	var report string
	if err := sc.Scan(&n.Name, &n.State, &n.ReportedKey, &n.ApprovedKey, &n.Endpoint,
		&n.Network, &n.DNS, &first, &last, &report); err != nil {
		return Node{}, err
	}
	n.FirstSeen, n.LastPull = fromUnix(first), fromUnix(last)
	_ = unmarshalReport(report, &n.Report)
	return n, nil
}

// Node returns one node.
func (s *Store) Node(ctx context.Context, name string) (Node, error) {
	n, err := scanNode(
		s.db.QueryRowContext(ctx, `SELECT `+nodeCols+` FROM nodes WHERE name = ?`, name),
	)
	if errors.Is(err, sql.ErrNoRows) {
		return Node{}, ErrNotFound
	}
	return n, err
}

// Nodes returns every node, by name.
func (s *Store) Nodes(ctx context.Context) ([]Node, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+nodeCols+` FROM nodes ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Node{}
	for rows.Next() {
		n, err := scanNode(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// RecordPull stores one pull of a node: it creates a pending node on its first pull, and makes an
// approved node
// pending again when its key is not the approved one. It returns the node after the pull.
func (s *Store) RecordPull(
	ctx context.Context,
	name, key string,
	rep Report,
	at time.Time,
) (Node, error) {
	body, err := marshalReport(rep)
	if err != nil {
		return Node{}, err
	}
	var out Node
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		n, err := scanNode(
			tx.QueryRowContext(ctx, `SELECT `+nodeCols+` FROM nodes WHERE name = ?`, name),
		)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			n = Node{Name: name, State: NodePending, FirstSeen: at}
		case err != nil:
			return err
		}
		n.ReportedKey, n.LastPull, n.Report = key, at, rep
		if n.State == NodeApproved && n.ApprovedKey != key {
			n.State = NodePending
		}
		_, err = tx.ExecContext(
			ctx,
			`INSERT INTO nodes (`+nodeCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(name) DO UPDATE SET state = excluded.state,
			reported_key = excluded.reported_key,
			last_pull = excluded.last_pull, report = excluded.report`,
			n.Name,
			n.State,
			n.ReportedKey,
			n.ApprovedKey,
			n.Endpoint,
			n.Network,
			n.DNS,
			unix(n.FirstSeen),
			unix(n.LastPull),
			body,
		)
		out = n
		return err
	})
	return out, err
}

// Approve approves the key the node reported last, with the client settings of the node. key must
// be that
// reported key: an approval of a key that changed meanwhile fails.
func (s *Store) Approve(ctx context.Context, name, key, endpoint, network, dns string) error {
	res, err := s.db.ExecContext(
		ctx,
		`UPDATE nodes SET state = ?, approved_key = ?, endpoint = ?, network = ?, dns = ?
		WHERE name = ? AND reported_key = ?`,
		NodeApproved,
		key,
		endpoint,
		network,
		dns,
		name,
		key,
	)
	return oneRow(res, err)
}

// Unapprove makes a node pending and forgets its approved key. Its peers stay; the node keeps the
// peer set it has
// until it is approved again.
func (s *Store) Unapprove(ctx context.Context, name string) error {
	res, err := s.db.ExecContext(
		ctx,
		`UPDATE nodes SET state = ?, approved_key = '' WHERE name = ?`,
		NodePending,
		name,
	)
	return oneRow(res, err)
}

// DeleteNode forgets a node that has no active peer.
func (s *Store) DeleteNode(ctx context.Context, name string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM nodes WHERE name = ?`, name)
	return oneRow(res, err)
}

func oneRow(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

const peerCols = `id, node, name, owner, kind, public_key, epoch, address, ` +
	`created, expires, revoked`

func scanPeer(sc interface{ Scan(...any) error }) (Peer, error) {
	var p Peer
	var created, expires, revoked int64
	if err := sc.Scan(&p.ID, &p.Node, &p.Name, &p.Owner, &p.Kind, &p.PublicKey, &p.Epoch,
		&p.Address, &created, &expires, &revoked); err != nil {
		return Peer{}, err
	}
	p.Created, p.Expires, p.Revoked = fromUnix(created), fromUnix(expires), fromUnix(revoked)
	return p, nil
}

// Peer returns one peer.
func (s *Store) Peer(ctx context.Context, id string) (Peer, error) {
	p, err := scanPeer(s.db.QueryRowContext(ctx, `SELECT `+peerCols+` FROM peers WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Peer{}, ErrNotFound
	}
	return p, err
}

// Peers returns the peers of node ("" for all), newest first.
func (s *Store) Peers(ctx context.Context, node string) ([]Peer, error) {
	q, args := `SELECT `+peerCols+` FROM peers ORDER BY created DESC, id`, []any{}
	if node != "" {
		q, args = `SELECT `+peerCols+` FROM peers WHERE node = ? ORDER BY created DESC, id`, []any{
			node,
		}
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Peer{}
	for rows.Next() {
		p, err := scanPeer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// AddPeer stores a new peer. The caller picks the address with nextAddress inside the same call, so
// two adds cannot take the same address: alloc gets the addresses in use on the node and returns
// the new one.
func (s *Store) AddPeer(
	ctx context.Context,
	p Peer,
	alloc func(used []string) (string, error),
) (Peer, error) {
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(
			ctx,
			`SELECT address FROM peers WHERE node = ? AND revoked = 0`,
			p.Node,
		)
		if err != nil {
			return err
		}
		var used []string
		for rows.Next() {
			var a string
			if err := rows.Scan(&a); err != nil {
				_ = rows.Close()
				return err
			}
			used = append(used, a)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if p.Address, err = alloc(used); err != nil {
			return err
		}
		_, err = tx.ExecContext(
			ctx,
			`INSERT INTO peers (`+peerCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			p.ID,
			p.Node,
			p.Name,
			p.Owner,
			p.Kind,
			p.PublicKey,
			p.Epoch,
			p.Address,
			unix(p.Created),
			unix(p.Expires),
			unix(p.Revoked),
		)
		return err
	})
	return p, err
}

// Revoke marks a peer revoked at t. Revoking a revoked peer is not an error.
func (s *Store) Revoke(ctx context.Context, id string, t time.Time) error {
	res, err := s.db.ExecContext(
		ctx,
		`UPDATE peers SET revoked = CASE WHEN revoked = 0 THEN ? ELSE revoked END WHERE id = ?`,
		unix(t),
		id,
	)
	return oneRow(res, err)
}

// Rotate moves an active peer to the next epoch with a new public key.
func (s *Store) Rotate(ctx context.Context, id string, epoch int, pub string) error {
	res, err := s.db.ExecContext(
		ctx,
		`UPDATE peers SET epoch = ?, public_key = ? WHERE id = ? AND revoked = 0`,
		epoch,
		pub,
		id,
	)
	return oneRow(res, err)
}

// Extend sets a new expiry of an active peer.
func (s *Store) Extend(ctx context.Context, id string, expires time.Time) error {
	res, err := s.db.ExecContext(
		ctx,
		`UPDATE peers SET expires = ? WHERE id = ? AND revoked = 0`,
		unix(expires),
		id,
	)
	return oneRow(res, err)
}

func (s *Store) inTx(ctx context.Context, f func(tx *sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	// A rollback after a commit is a no-op that returns sql.ErrTxDone.
	defer func() { _ = tx.Rollback() }()
	if err := f(tx); err != nil {
		return err
	}
	return tx.Commit()
}
