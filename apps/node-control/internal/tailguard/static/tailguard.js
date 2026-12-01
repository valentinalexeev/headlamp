// headlamp console: the WireGuard peers of tailguard nodes (#393). Needs /_ui/hl.js first (the shell loads it).
// Everything that came from the network, the node reports included, goes in through textContent only.
(function () {
  'use strict';
  var hl = window.hl;
  if (!hl) { return; }

  var POLL_MS = 15000;
  var $ = function (id) { return document.getElementById(id); };

  function show(id, text) {
    var e = $(id);
    e.textContent = text || '';
    e.hidden = !text;
  }

  function act(method, url, body, done) {
    show('error', '');
    return hl.api(method, url, body).then(function (data) {
      if (done) { done(data); }
      refresh();
    }, function (e) { show('error', e.message); });
  }

  function showConfig(data) {
    var d = hl.obj(data);
    $('configtext').textContent = hl.plain(d.config, 4000);
    $('config').hidden = false;
  }

  function cell(tr, text) { tr.appendChild(hl.el('td', null, text)); }
  function unix(v) { return v ? new Date(v * 1000).toISOString() : ''; }

  function nodeRow(n) {
    var tr = hl.el('tr');
    cell(tr, hl.plain(n.name, 63));
    var st = n.key_changed ? hl.status('crit', 'Key changed') :
      n.state === 'approved' ? hl.status(n.stale ? 'warn' : 'ok', n.stale ? 'Stale' : 'Approved') :
        hl.status('warn', 'Waits for approval');
    var td = hl.el('td'); td.appendChild(st); tr.appendChild(td);
    cell(tr, hl.plain(n.fingerprint, 16) + '…');
    var rep = hl.obj(n.report);
    cell(tr, hl.plain(rep.exit_node, 100) || 'none');
    var eg = hl.obj(rep.egress);
    cell(tr, !eg.checked ? 'unknown' : eg.ok ? 'OK' : 'Fails: ' + hl.plain(eg.error, 100));
    cell(tr, hl.relTime(n.last_pull, Date.now()));
    var acts = hl.el('td', 'rowbtns');
    if (n.state !== 'approved') {
      acts.appendChild(hl.button('Approve', null, null, function () {
        var key = window.prompt('Run "wg show wg0 public-key" on the node. Type the key it shows:');
        if (!key) { return; }
        if (key.trim() !== n.reported_key) { show('error', 'The key is not the key that the node reported. Do not approve.'); return; }
        var endpoint = window.prompt('Endpoint that clients connect to (host:port):', n.endpoint || '');
        if (!endpoint) { return; }
        var network = window.prompt('Client network inside the wg0 address range (CIDR):', n.network || '');
        if (!network) { return; }
        var dns = window.prompt('DNS server for clients (empty for none):', n.dns || '') || '';
        act('POST', '/tailguard/nodes/' + encodeURIComponent(n.name) + '/approve',
          { key: key.trim(), endpoint: endpoint, network: network, dns: dns });
      }));
    } else {
      acts.appendChild(hl.button('Unapprove', null, null, function () {
        if (window.confirm('Unapprove ' + n.name + '? It keeps its peers but gets no changes.')) {
          act('POST', '/tailguard/nodes/' + encodeURIComponent(n.name) + '/unapprove', {});
        }
      }));
    }
    tr.appendChild(acts);
    return tr;
  }

  function peerRow(p) {
    var tr = hl.el('tr');
    cell(tr, hl.plain(p.name, 64));
    cell(tr, hl.plain(p.node, 63));
    cell(tr, hl.plain(p.owner, 64));
    cell(tr, hl.plain(p.address, 50));
    cell(tr, (p.kind === 'client' ? 'own ' : 'derived ') + hl.plain(p.public_key, 8) + '…');
    cell(tr, p.revoked ? 'revoked' : (p.active ? '' : 'expired ') + hl.relTime(p.expires, Date.now()));
    cell(tr, p.last_handshake ? hl.relTime(unix(p.last_handshake), Date.now()) : 'never');
    var acts = hl.el('td', 'rowbtns');
    if (!p.revoked) {
      var base = '/tailguard/peers/' + encodeURIComponent(p.id);
      acts.appendChild(hl.button('Rotate', null, null, function () {
        var body = {};
        if (p.kind === 'client') {
          var k = window.prompt('The new public key of the client:');
          if (!k) { return; }
          body.public_key = k.trim();
        } else if (!window.confirm('Rotate ' + p.name + '? The old configuration stops working.')) { return; }
        act('POST', base + '/rotate', body, showConfig);
      }));
      acts.appendChild(hl.button('Extend', null, null, function () {
        var d = window.prompt('Valid for how many days from now?');
        if (d) { act('POST', base + '/extend', { days: parseInt(d, 10) || 0 }); }
      }));
      acts.appendChild(hl.button('Revoke', null, 'danger', function () {
        if (window.confirm('Revoke ' + p.name + '? The node removes it at its next pull.')) {
          act('POST', base + '/revoke', {});
        }
      }));
    }
    tr.appendChild(acts);
    return tr;
  }

  function render(state) {
    state = hl.obj(state);
    var nodes = hl.arr(state.nodes), peers = hl.arr(state.peers);
    $('sub').textContent = nodes.length + ' nodes with ' + state.tag + ', ' + peers.length + ' peers';
    hl.clear($('nodes'));
    nodes.forEach(function (n) { $('nodes').appendChild(nodeRow(hl.obj(n))); });
    hl.clear($('peers'));
    peers.forEach(function (p) { $('peers').appendChild(peerRow(hl.obj(p))); });
    var sel = $('addnode'), cur = sel.value;
    hl.clear(sel);
    nodes.forEach(function (n) {
      if (n.state !== 'approved') { return; }
      var o = hl.el('option', null, hl.plain(n.name, 63));
      o.value = n.name;
      sel.appendChild(o);
    });
    if (cur) { sel.value = cur; }
    $('adddays').placeholder = String(state.peer_days || '');
  }

  function refresh() {
    return hl.api('GET', '/tailguard/state.json').then(render, function (e) { show('error', e.message); });
  }

  $('addform').addEventListener('submit', function (ev) {
    ev.preventDefault();
    act('POST', '/tailguard/peers', {
      node: $('addnode').value, name: $('addname').value, owner: $('addowner').value,
      days: parseInt($('adddays').value, 10) || 0, public_key: $('addkey').value.trim()
    }, function (data) { showConfig(data); $('addform').reset(); });
  });

  hl.poll(refresh, POLL_MS);
})();
