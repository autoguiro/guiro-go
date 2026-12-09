package hangui

import (
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// DefaultPort is the port of `hangui serve` when nothing else is set (D15).
const DefaultPort = 7357

// FreePort as Options.Port asks Start for its own server on a free port
// (`hangui serve --port 0`), even when another hangui already listens on the
// default one. Use it for parallel test processes. HANGUI_PORT=0 means the
// same.
const FreePort = -1

// Options configure Connect, Start, Launch and EnsureBinary. Empty fields
// are taken from the environment, then from the defaults (contracts.md
// §11.1):
//
//	address  URL or Port  HANGUI_URL, then HANGUI_PORT   http://127.0.0.1:7357
//	token    Token        HANGUI_TOKEN                   the server's state file (loopback only)
//	binary   Binary       HANGUI_BIN                     PATH, cache, download (§11.6)
//	timeout  Timeout      HANGUI_TIMEOUT_MS              5 s
type Options struct {
	// URL of the server, e.g. "http://127.0.0.1:7357". Wins over Port.
	URL string
	// Port on 127.0.0.1; FreePort asks Start for a server on a free port.
	Port int
	// Token for `Authorization: Bearer`.
	Token string
	// Binary is the path of the hangui executable for Start.
	Binary string
	// Fixture makes Start run `hangui serve --fixture <Fixture>`: a recorded
	// tree instead of the desktop (for tests of the SDK itself).
	Fixture string
	// Args are extra arguments for `hangui serve` (e.g. "--keep-apps").
	Args []string
	// Timeout is the default auto-wait of actions, inspect, wait and
	// screenshot; per call it is changed with hangui.Timeout(d).
	Timeout time.Duration
	// StartTimeout bounds the wait for a started server to be ready
	// (HANGUI_START_TIMEOUT_MS, default 10 s).
	StartTimeout time.Duration
	// Log receives the stderr of a server started by Start (one line per
	// request). By default it is kept only to explain a failed start.
	Log io.Writer
}

// resolved is Options after the environment and the defaults.
type resolved struct {
	url      string // without a trailing slash
	port     int    // 0 with FreePort
	freePort bool
	token    string
	timeout  time.Duration
	startTO  time.Duration
}

func envDuration(name string, def time.Duration) (time.Duration, error) {
	v := strings.TrimSpace(os.Getenv(name))
	if v == "" {
		return def, nil
	}
	ms, err := strconv.Atoi(v)
	if err != nil || ms < 0 {
		return 0, sdkError(CodeUsage, fmt.Sprintf("%s=%q is not a number of milliseconds", name, v),
			fmt.Sprintf("set %s to a whole number, e.g. 5000", name), err)
	}
	return time.Duration(ms) * time.Millisecond, nil
}

func (o *Options) resolve() (*resolved, error) {
	r := &resolved{}
	switch {
	case o.URL != "":
		r.url = o.URL
	case o.Port == FreePort:
		r.freePort = true
	case o.Port > 0:
		r.url = fmt.Sprintf("http://127.0.0.1:%d", o.Port)
	case os.Getenv("HANGUI_URL") != "":
		r.url = os.Getenv("HANGUI_URL")
	case os.Getenv("HANGUI_PORT") != "":
		v := strings.TrimSpace(os.Getenv("HANGUI_PORT"))
		p, err := strconv.Atoi(v)
		if err != nil || p < 0 || p > 65535 {
			return nil, sdkError(CodeUsage, fmt.Sprintf("HANGUI_PORT=%q is not a port", v),
				"set HANGUI_PORT to a number from 0 to 65535", err)
		}
		if p == 0 {
			r.freePort = true
		} else {
			r.url = fmt.Sprintf("http://127.0.0.1:%d", p)
		}
	default:
		r.url = fmt.Sprintf("http://127.0.0.1:%d", DefaultPort)
	}
	if r.url != "" {
		r.url = strings.TrimRight(r.url, "/")
		u, err := url.Parse(r.url)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return nil, sdkError(CodeUsage, fmt.Sprintf("%q is not an http URL of a hangui server", r.url),
				"use a URL like http://127.0.0.1:7357", err)
		}
		r.port = urlPort(u)
	}
	r.token = o.Token
	if r.token == "" {
		r.token = os.Getenv("HANGUI_TOKEN")
	}
	var err error
	r.timeout = o.Timeout
	if r.timeout == 0 {
		if r.timeout, err = envDuration("HANGUI_TIMEOUT_MS", 5*time.Second); err != nil {
			return nil, err
		}
	}
	r.startTO = o.StartTimeout
	if r.startTO == 0 {
		if r.startTO, err = envDuration("HANGUI_START_TIMEOUT_MS", 10*time.Second); err != nil {
			return nil, err
		}
	}
	return r, nil
}

func urlPort(u *url.URL) int {
	if p := u.Port(); p != "" {
		n, _ := strconv.Atoi(p)
		return n
	}
	if u.Scheme == "https" {
		return 443
	}
	return 80
}

func isLoopback(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	h := u.Hostname()
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}
