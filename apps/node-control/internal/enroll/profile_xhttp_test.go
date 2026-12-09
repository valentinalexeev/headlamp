package enroll

import (
	"encoding/json"
	"strings"
	"testing"
)

const xEnc = "mlkem768x25519plus.native.0rtt.CLIENTHALFfake"

// xhttpCfg is multiCfg with XHTTP on the first bridge (#520).
func xhttpCfg() IngressConfig {
	c := multiCfg
	c.Ingresses = append([]Ingress(nil), multiCfg.Ingresses...)
	c.Ingresses[0].XHTTP = &XHTTP{EdgeHost: "edge.example.com", Path: "/abcdefabcdefabcdef12", DataKey: "X-Data",
		MaxEachPostBytes: 12000, Enc: xEnc}
	return c
}

func TestXHTTPClashProfile(t *testing.T) {
	cfg, d := xhttpCfg(), multiDevice()
	out, err := RenderClashProfile(cfg, d)
	if err != nil {
		t.Fatal(err)
	}
	var p struct {
		Proxies []map[string]any `json:"proxies"`
		Groups  []map[string]any `json:"proxy-groups"`
	}
	if err := json.Unmarshal(out, &p); err != nil {
		t.Fatal(err)
	}
	px, gr := map[string]map[string]any{}, map[string]map[string]any{}
	for _, x := range p.Proxies {
		px[x["name"].(string)] = x
	}
	for _, g := range p.Groups {
		gr[g["name"].(string)] = g
	}
	for _, m := range Modes {
		x := px[m+"-ingress-1-xhttp"]
		uuid, _ := cfg.UUIDFor(cfg.Ingresses[0], m, d.UUIDs[m])
		if x == nil || x["server"] != "edge.example.com" || x["uuid"] != uuid || x["encryption"] != xEnc ||
			x["network"] != "xhttp" || x["flow"] != nil {
			t.Fatalf("%s proxy: %v", m, x)
		}
		o := x["xhttp-opts"].(map[string]any)
		if o["path"] != "/abcdefabcdefabcdef12" || o["mode"] != "packet-up" || o["uplink-http-method"] != "GET" ||
			o["uplink-data-key"] != "X-Data" || o["sc-max-each-post-bytes"] != 12000.0 {
			t.Fatalf("%s opts: %v", m, o)
		}
		if _, ok := px[m+"-ingress-2-xhttp"]; ok {
			t.Fatal("a bridge without xhttp got an XHTTP proxy")
		}
		top := gr[m]
		if top["type"] != "fallback" || !equalAny(top["proxies"].([]any), []any{m + "#direct", m + "#edge"}) {
			t.Fatalf("%s top: %v", m, top)
		}
		if !equalAny(gr[m+"#edge"]["proxies"].([]any), []any{m + "-ingress-1-xhttp"}) {
			t.Fatalf("%s edge: %v", m, gr[m+"#edge"])
		}
		if !equalAny(gr[m+"#direct"]["proxies"].([]any), []any{m + "-ingress-1", m + "-ingress-2"}) {
			t.Fatalf("%s direct: %v", m, gr[m+"#direct"])
		}
	}
	if strings.Contains(string(out), "X-Edge-Key") {
		t.Fatal("edge secret header in a profile")
	}
}

// The other formats do not change when a bridge has XHTTP.
func TestXHTTPOtherFormatsUnchanged(t *testing.T) {
	for _, f := range []string{FormatSingBox, FormatStash, FormatURIList} {
		a, _, err := RenderFormat(multiCfg, multiDevice(), f)
		b, _, err2 := RenderFormat(xhttpCfg(), multiDevice(), f)
		if err != nil || err2 != nil || string(a) != string(b) {
			t.Fatalf("%s changed: %v %v", f, err, err2)
		}
	}
	// without the client half of the encryption, clash does not change either
	c := xhttpCfg()
	c.Ingresses[0].XHTTP.Enc = ""
	a, _ := RenderClashProfile(multiCfg, multiDevice())
	b, _ := RenderClashProfile(c, multiDevice())
	if string(a) != string(b) {
		t.Fatal("clash changed without XHTTP_ENC")
	}
}

func TestXHTTPSingleBridgeIsGrouped(t *testing.T) {
	cfg := IngressConfig{ProfileName: "tunnel", LinkHost: "b.example.com", Ingresses: []Ingress{{Name: "b", Host: "b.example.com",
		PublicKey: zeroKey, ShortID: "0a", SNI: "s.example.com", Port: 443, UUIDs: "base",
		XHTTP: &XHTTP{EdgeHost: "e.example.com", Path: "/abcdefabcdefabcdef12", DataKey: "X-Data", MaxEachPostBytes: 8000, Enc: xEnc}}}}
	cl, err := RenderClashProfile(cfg, multiDevice())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"name": "auto-b"`, `"name": "auto-b-xhttp"`, `"name": "auto#direct"`, `"proxies": ["auto-b"]`} {
		if !strings.Contains(string(cl), want) {
			t.Fatalf("missing %s in %s", want, cl)
		}
	}
	plain := cfg
	plain.Ingresses = []Ingress{cfg.Ingresses[0]}
	plain.Ingresses[0].XHTTP = nil
	a, _ := RenderProfile(plain, multiDevice())
	b, _ := RenderProfile(cfg, multiDevice())
	if string(a) != string(b) {
		t.Fatal("sing-box of a single bridge changed")
	}
}

func TestXHTTPConfig(t *testing.T) {
	base := `{"profile_name":"t","link_host":"l.example.com","ingresses":[{"name":"a-1","host":"a.example.com","public_key":"K","short_id":"0a","uuids":"base"%s}]}`
	good := `,"xhttp":{"edge_host":"e.example.com","path":"/abcdefabcdefabcdef12"}`
	cfg, err := ParseIngressConfig([]byte(strings.Replace(base, "%s", good, 1)))
	if err != nil || cfg.Ingresses[0].XHTTP == nil || cfg.Ingresses[0].XHTTP.DataKey != "X-Data" || cfg.Ingresses[0].XHTTP.MaxEachPostBytes != 12000 {
		t.Fatalf("%+v %v", cfg, err)
	}
	for _, bad := range []string{`,"xhttp":{"edge_host":"e","path":"/abcdefabcdefabcdef12"}`,
		`,"xhttp":{"edge_host":"e.example.com","path":"/short"}`,
		`,"xhttp":{"edge_host":"e.example.com","path":"/abcdefabcdefabcdef12","max_each_post_bytes":99999}`,
		`,"xhttp":{"edge_host":"e.example.com","path":"/abcdefabcdefabcdef12","enc":"x"}`, `,"xhttp":1`} {
		if _, err := ParseIngressConfig([]byte(strings.Replace(base, "%s", bad, 1))); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	r, err := NewRegistry(RegistryConfig{Cfg: cfg, Getenv: func(k string) string {
		return map[string]string{"AGENT_TOKEN": "t", "XHTTP_ENC_A_1": xEnc}[k]
	}, AgentURL: "http://agent.invalid"})
	if err != nil {
		t.Fatal(err)
	}
	ing := r.First().Ingress
	if ing.XHTTP.Enc != xEnc || cfg.Ingresses[0].XHTTP.Enc != "" {
		t.Fatalf("enc %q (config copy %q)", ing.XHTTP.Enc, cfg.Ingresses[0].XHTTP.Enc)
	}
	if b, _ := json.Marshal(ing); strings.Contains(string(b), "CLIENTHALF") {
		t.Fatalf("the encryption is serialised: %s", b)
	}
}

func TestXHTTPInfoAndFingerprint(t *testing.T) {
	body := `{"name":"b","host":"b.example.com","port":443,"sni":"b.example.com","public_key":"K","short_id":"0a"}`
	old, _ := parseInfo("b", []byte(body))
	x, err := parseInfo("b", []byte(strings.TrimSuffix(body, "}")+
		`,"xhttp":{"edge_host":"e.example.com","path":"/abcdefabcdefabcdef12","data_key":"X-Data","max_each_post_bytes":12000}}`))
	if err != nil || x.ing.XHTTP == nil || x.ing.XHTTP.EdgeHost != "e.example.com" {
		t.Fatalf("%+v %v", x, err)
	}
	if old.fp == x.fp {
		t.Fatal("adding XHTTP must need a new approval")
	}
}
