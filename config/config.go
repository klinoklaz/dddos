package config

import (
	"net/http"
	"net/url"
	"slices"
	"sync/atomic"
	"time"
)

type cache struct {
	Capacity memory `json:"capacity" yaml:"capacity"`
	MaxBody  memory `json:"max_body" yaml:"max_body"`
}

type server struct {
	ListenAddr     string   `json:"listen_addr" yaml:"listen_addr"`
	IdleTimeout    duration `json:"idle_timeout" yaml:"idle_timeout"`
	ReadTimeout    duration `json:"read_timeout" yaml:"read_timeout"`
	WriteTimeout   duration `json:"write_timeout" yaml:"write_timeout"`
	FetchTimeout   duration `json:"fetch_timeout" yaml:"fetch_timeout"`
	RealIPHeader   string   `json:"real_ip_header" yaml:"real_ip_header"`
	Telemetry      string   `json:"telemetry" yaml:"telemetry"`
	TelemetryPprof bool     `json:"telemetry_pprof" yaml:"telemetry_pprof"`
}

type turnstile struct {
	SiteKey       string   `json:"site_key" yaml:"site_key"`
	SecretKey     string   `json:"secret_key" yaml:"secret_key"`
	SessionTTL    duration `json:"session_ttl" yaml:"session_ttl"`
	ChallengePage string   `json:"challenge_page" yaml:"challenge_page"`
}

func (t *turnstile) Enabled() bool {
	return (t.SiteKey != "" || t.ChallengePage != "") && t.SecretKey != ""
}

type log struct {
	Level    string `json:"level" yaml:"level"`
	Sampling bool   `json:"sampling" yaml:"sampling"`
	UseJSON  bool   `json:"use_json" yaml:"use_json"`
	Location string `json:"location" yaml:"location"`
}

type rules struct {
	Targets      map[string]urlurl `json:"targets" yaml:"targets"`
	Target       urlurl            `json:"target" yaml:"target"`
	StatusFilter []int             `json:"status_filter" yaml:"status_filter"`
	VaryHeaders  []string          `json:"vary_headers" yaml:"vary_headers"`
	AllowAuth    bool              `json:"allow_auth" yaml:"allow_auth"`
	CheckMobile  bool              `json:"check_mobile" yaml:"check_mobile"`
}

func (r *rules) GetTarget(host string) *url.URL {
	if r.SingleTarget() {
		return r.Target.Val
	}
	return r.Targets[host].Val
}

func (r *rules) SingleTarget() bool {
	return r.Target.Val != nil
}

type everything struct {
	Cache     cache     `json:"cache" yaml:"cache"`
	Server    server    `json:"server" yaml:"server"`
	Log       log       `json:"log" yaml:"log"`
	Rules     rules     `json:"rules" yaml:"rules"`
	Turnstile turnstile `json:"turnstile" yaml:"turnstile"`
}

func (e everything) clone() everything {
	cln := e
	cln.Rules.Target = e.Rules.Target.clone()
	if e.Rules.Targets != nil {
		cln.Rules.Targets = make(map[string]urlurl, len(e.Rules.Targets))
	}
	for k := range e.Rules.Targets {
		cln.Rules.Targets[k] = e.Rules.Targets[k].clone()
	}
	cln.Rules.VaryHeaders = slices.Clone(e.Rules.VaryHeaders)
	cln.Rules.StatusFilter = slices.Clone(e.Rules.StatusFilter)
	return cln
}

var cfg atomic.Pointer[everything]

var defaults = everything{
	Cache: cache{
		Capacity: 300 << 20,
		MaxBody:  225 << 20,
	},
	Server: server{
		ListenAddr:   ":3456",
		IdleTimeout:  duration{30 * time.Second},
		ReadTimeout:  duration{30 * time.Second},
		WriteTimeout: duration{30 * time.Second},
		FetchTimeout: duration{30 * time.Second},
	},
	Log: log{
		Level:    "info",
		Location: "stderr",
	},
	Rules: rules{
		StatusFilter: []int{http.StatusOK},
	},
	Turnstile: turnstile{
		SessionTTL: duration{30 * time.Minute},
	},
}

func init() {
	cfg.Store(&defaults)
}
