package hangui

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestConformance runs the hangui conformance suite (contracts.md §11.5,
// conformance/README.md of the hangui release) against `hangui serve --port
// 0 --fixture …`, started the way the SDK starts it.

type confSuite struct {
	Format    int         `json:"format"`
	Protocol  int         `json:"protocol"`
	Fixture   string      `json:"fixture"`
	Cases     []confCase  `json:"cases"`
	Processes []confProce `json:"processes"`
}

type confCase struct {
	Name  string     `json:"name"`
	Steps []confStep `json:"steps"`
}

type confStep struct {
	Request struct {
		Method  string            `json:"method"`
		Path    string            `json:"path"`
		Body    json.RawMessage   `json:"body"`
		RawBody *string           `json:"raw_body"`
		Auth    *bool             `json:"auth"`
		Token   *string           `json:"token"`
		Headers map[string]string `json:"headers"`
	} `json:"request"`
	Expect struct {
		Status      int             `json:"status"`
		ContentType string          `json:"content_type"`
		JSON        json.RawMessage `json:"json"`
		PNG         json.RawMessage `json:"png"`
	} `json:"expect"`
}

type confProce struct {
	Name   string   `json:"name"`
	Args   []string `json:"args"`
	Expect struct {
		Exit       *int            `json:"exit"`
		StderrJSON json.RawMessage `json:"stderr_json"`
	} `json:"expect"`
}

func TestConformance(t *testing.T) {
	dir := conformanceDir(t)
	data, err := os.ReadFile(filepath.Join(dir, "cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	var suite confSuite
	if err := json.Unmarshal(data, &suite); err != nil {
		t.Fatal(err)
	}
	if suite.Format != 1 {
		t.Fatalf("cases.json format %d; this runner reads format 1", suite.Format)
	}
	fixture := filepath.Join(dir, filepath.FromSlash(suite.Fixture))
	ctx := testCtx(t)
	c, err := Start(ctx, Options{Port: FreePort, Fixture: fixture})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	srv := c.server
	if srv == nil {
		t.Fatal("Start with FreePort did not start its own server")
	}
	defer func() { _ = c.Close() }()
	if c.health.Protocol != suite.Protocol {
		t.Fatalf("server protocol %d, suite protocol %d: binary and suite are from different versions", c.health.Protocol, suite.Protocol)
	}

	passed := 0
	for _, cs := range suite.Cases {
		ok := t.Run(cs.Name, func(t *testing.T) {
			resp, body := rawRequest(t, srv, "POST", "/v1/fixture/reset", nil, nil, true, nil)
			if resp.StatusCode != 200 {
				t.Fatalf("fixture/reset: HTTP %d %s", resp.StatusCode, body)
			}
			for i, st := range cs.Steps {
				runStep(t, srv, i, &st)
			}
		})
		if ok {
			passed++
		}
	}
	for _, p := range suite.Processes {
		ok := t.Run("process: "+p.Name, func(t *testing.T) { runProcess(t, srv, fixture, &p) })
		if ok {
			passed++
		}
	}
	total := len(suite.Cases) + len(suite.Processes)
	t.Logf("conformance: %d/%d passed (hangui %s, protocol %d)", passed, total, c.health.Version, c.health.Protocol)

	// Finishing: shutdown answers 200, the process exits 0 in 10 s, the
	// state file is gone.
	resp, body := rawRequest(t, srv, "POST", "/v1/shutdown", nil, nil, true, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("shutdown: HTTP %d %s", resp.StatusCode, body)
	}
	select {
	case <-srv.done:
	case <-time.After(10 * time.Second):
		t.Fatal("the server did not exit within 10 s of shutdown")
	}
	if code := srv.cmd.ProcessState.ExitCode(); code != 0 {
		t.Errorf("exit code after shutdown: %d", code)
	}
	if _, err := os.Stat(srv.stateFile); !os.IsNotExist(err) {
		t.Errorf("state file %s still exists after shutdown (%v)", srv.stateFile, err)
	}
}

func rawRequest(t *testing.T, srv *server, method, path string, body []byte, headers map[string]string, auth bool, token *string) (*http.Response, []byte) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, srv.url+path, rd)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = fmt.Sprintf("127.0.0.1:%d", srv.port)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if auth {
		tok := srv.token
		if token != nil {
			tok = *token
		}
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	for k, v := range headers {
		v = strings.ReplaceAll(v, "{port}", strconv.Itoa(srv.port))
		if strings.EqualFold(k, "Host") {
			req.Host = v
			continue
		}
		req.Header.Set(k, v)
	}
	client := &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, data
}

func runStep(t *testing.T, srv *server, i int, st *confStep) {
	t.Helper()
	rq := &st.Request
	var body []byte
	switch {
	case rq.RawBody != nil:
		body = []byte(*rq.RawBody)
	case len(rq.Body) > 0:
		body = rq.Body
	}
	auth := rq.Auth == nil || *rq.Auth
	resp, data := rawRequest(t, srv, rq.Method, rq.Path, body, rq.Headers, auth, rq.Token)
	where := fmt.Sprintf("step %d (%s %s)", i+1, rq.Method, rq.Path)
	ex := &st.Expect
	if resp.StatusCode != ex.Status {
		t.Fatalf("%s: status %d, want %d; body %s", where, resp.StatusCode, ex.Status, data)
	}
	if ex.ContentType != "" && !strings.HasPrefix(resp.Header.Get("Content-Type"), ex.ContentType) {
		t.Fatalf("%s: Content-Type %q, want %q…", where, resp.Header.Get("Content-Type"), ex.ContentType)
	}
	if len(ex.JSON) > 0 {
		var want, got any
		if err := json.Unmarshal(ex.JSON, &want); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &got); err != nil {
			t.Fatalf("%s: body is not JSON: %v: %s", where, err, data)
		}
		if msg := matchJSON(want, got, "$"); msg != "" {
			t.Fatalf("%s: %s\nbody: %s", where, msg, data)
		}
	}
	if len(ex.PNG) > 0 {
		sig := []byte("\x89PNG\r\n\x1a\n")
		if len(data) < 24 || !bytes.Equal(data[:8], sig) {
			t.Fatalf("%s: body is not a PNG", where)
		}
		got := map[string]any{
			"width":  float64(binary.BigEndian.Uint32(data[16:20])),
			"height": float64(binary.BigEndian.Uint32(data[20:24])),
		}
		var want any
		if err := json.Unmarshal(ex.PNG, &want); err != nil {
			t.Fatal(err)
		}
		if msg := matchJSON(want, got, "png"); msg != "" {
			t.Fatalf("%s: %s", where, msg)
		}
	}
}

func runProcess(t *testing.T, srv *server, fixture string, p *confProce) {
	args := make([]string, len(p.Args))
	for i, a := range p.Args {
		a = strings.ReplaceAll(a, "{port}", strconv.Itoa(srv.port))
		args[i] = strings.ReplaceAll(a, "{fixture}", fixture)
	}
	cmd := exec.Command(srv.bin, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		<-done
		t.Fatalf("%v did not exit within 10 s", args)
	}
	if p.Expect.Exit != nil && cmd.ProcessState.ExitCode() != *p.Expect.Exit {
		t.Fatalf("exit %d, want %d; stderr %s", cmd.ProcessState.ExitCode(), *p.Expect.Exit, stderr.String())
	}
	if len(p.Expect.StderrJSON) > 0 {
		last := ""
		for _, l := range strings.Split(stderr.String(), "\n") {
			if strings.TrimSpace(l) != "" {
				last = strings.TrimSpace(l)
			}
		}
		var want, got any
		if err := json.Unmarshal(p.Expect.StderrJSON, &want); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(last), &got); err != nil {
			t.Fatalf("last stderr line is not JSON: %q", last)
		}
		if msg := matchJSON(want, got, "stderr"); msg != "" {
			t.Fatal(msg)
		}
	}
}

// matchJSON applies the matching rule of the conformance README; "" means
// a match.
func matchJSON(want, got any, path string) string {
	switch w := want.(type) {
	case string:
		if w == "$any" {
			return ""
		}
		if g, ok := got.(string); !ok || g != w {
			return fmt.Sprintf("%s: got %s, want %q", path, show(got), w)
		}
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			return fmt.Sprintf("%s: got %s, want an object", path, show(got))
		}
		for k, wv := range w {
			gv, present := g[k]
			if s, isStr := wv.(string); isStr && s == "$absent" {
				if present {
					return fmt.Sprintf("%s.%s: present (%s), want absent", path, k, show(gv))
				}
				continue
			}
			if !present {
				return fmt.Sprintf("%s.%s: absent", path, k)
			}
			if msg := matchJSON(wv, gv, path+"."+k); msg != "" {
				return msg
			}
		}
	case []any:
		g, ok := got.([]any)
		if !ok {
			return fmt.Sprintf("%s: got %s, want an array", path, show(got))
		}
		if len(g) != len(w) {
			return fmt.Sprintf("%s: %d items, want %d: %s", path, len(g), len(w), show(got))
		}
		for i := range w {
			if msg := matchJSON(w[i], g[i], fmt.Sprintf("%s[%d]", path, i)); msg != "" {
				return msg
			}
		}
	case float64:
		g, ok := got.(float64)
		if !ok || math.Abs(g-w) > 1e-9 {
			return fmt.Sprintf("%s: got %s, want %v", path, show(got), w)
		}
	default:
		if want != got {
			return fmt.Sprintf("%s: got %s, want %v", path, show(got), want)
		}
	}
	return ""
}

func show(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
