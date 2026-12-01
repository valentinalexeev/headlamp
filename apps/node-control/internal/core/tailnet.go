package core

import (
	"context"
	"net"
	"net/netip"
	"sync"
	"time"
)

// Tailnet is the network seam: listeners and dialing go through it so the
// real implementation (tsnet) can be replaced by plain TCP in tests.
type Tailnet interface {
	ListenAdmin() (net.Listener, error)
	ListenPublic() (net.Listener, error)
	Dial(ctx context.Context, network, addr string) (net.Conn, error)
	WhoIs(ctx context.Context, remoteAddr string) (login string, tags []string, err error)
}

// Healther is an optional Tailnet capability: whether the node is on the tailnet now (#196).
// HEALTH_LISTEN uses it.
type Healther interface {
	Healthy(ctx context.Context) error
}

// NodeNamer is an optional Tailnet capability: the node name (the first label of its MagicDNS
// name, which is the headscale given name) and the tags of the caller at remoteAddr. The tailguard
// peer module (#393) needs it to know which node pulls; without it that module refuses to start.
type NodeNamer interface {
	WhoIsNode(ctx context.Context, remoteAddr string) (name string, tags []string, err error)
}

// DNSListener is an optional Tailnet capability: listeners for a DNS server on the node's own tailnet address, port
// 53 (serve, #117). A Tailnet without it cannot answer DNS; the serve module then refuses to start its zone.
type DNSListener interface {
	ListenDNS() (net.PacketConn, net.Listener, error)
}

// Local is a plain-TCP Tailnet for tests: both listeners bind host:0.
type Local struct {
	host        string
	mu          sync.Mutex
	admin       net.Listener
	public      net.Listener
	adminReady  chan struct{}
	publicReady chan struct{}
}

// NewLocal returns a Local tailnet bound to host (for example "127.0.0.1").
func NewLocal(host string) *Local {
	return &Local{host: host, adminReady: make(chan struct{}), publicReady: make(chan struct{})}
}

func (l *Local) listen(slot *net.Listener, ready chan struct{}) (net.Listener, error) {
	ln, err := net.Listen("tcp", net.JoinHostPort(l.host, "0"))
	if err != nil {
		return nil, err
	}
	l.mu.Lock()
	*slot = ln
	l.mu.Unlock()
	close(ready)
	return ln, nil
}

func (l *Local) ListenAdmin() (net.Listener, error)  { return l.listen(&l.admin, l.adminReady) }
func (l *Local) ListenPublic() (net.Listener, error) { return l.listen(&l.public, l.publicReady) }

func (l *Local) wait(ready chan struct{}, slot *net.Listener) string {
	select {
	case <-ready:
	case <-time.After(5 * time.Second):
		return ""
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return (*slot).Addr().String()
}

// AdminAddr waits for the admin listener and returns its address ("" on timeout).
func (l *Local) AdminAddr() string { return l.wait(l.adminReady, &l.admin) }

// PublicAddr waits for the public listener and returns its address ("" on timeout).
func (l *Local) PublicAddr() string { return l.wait(l.publicReady, &l.public) }

// AdminListened reports whether ListenAdmin was ever called.
func (l *Local) AdminListened() bool {
	select {
	case <-l.adminReady:
		return true
	default:
		return false
	}
}

// PublicListened reports whether ListenPublic was ever called.
func (l *Local) PublicListened() bool {
	select {
	case <-l.publicReady:
		return true
	default:
		return false
	}
}

func (l *Local) Dial(ctx context.Context, network, addr string) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, network, addr)
}

// WhoIs is a test-only stub: it always reports login "local" and no tags.
func (l *Local) WhoIs(ctx context.Context, remoteAddr string) (string, []string, error) {
	return "local", nil, nil
}

// WhoIsNode answers like WhoIs, as a node named "local" with no tags.
func (l *Local) WhoIsNode(ctx context.Context, remoteAddr string) (string, []string, error) {
	return "local", nil, nil
}

// PeerVersions is an optional Tailnet capability: the tailscale version of a peer, by its tailnet
// address (#195).
type PeerVersions interface {
	PeerVersion(ctx context.Context, ip string) (string, error)
}

// TailnetDNS is the DNS part of this node's netmap (#286): the MagicDNS suffix (the headscale
// base_domain), the headscale dns.extra_records, and the node's own tailnet IPv4 address (where its
// DNS server listens).
type TailnetDNS struct {
	Suffix string
	Extra  []ExtraRecord
	Self4  netip.Addr
}

// ExtraRecord is one A or AAAA record of the headscale dns.extra_records.
type ExtraRecord struct {
	Name string
	Addr netip.Addr
}

// DNSReader is an optional Tailnet capability: read TailnetDNS from the current netmap. A Tailnet
// without it gives the tailnet DNS module no extra_records and no suffix.
type DNSReader interface {
	TailnetDNS(ctx context.Context) (TailnetDNS, error)
}
