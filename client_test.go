package guiro

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// The SDK surface (contracts.md §11.2–§11.4) against the fixture server.

func TestFixtureSurface(t *testing.T) {
	c := startFixture(t)
	ctx := testCtx(t)
	if !c.OwnsServer() || !c.ServerInfo().Fixture || c.ServerInfo().Protocol != Protocol {
		t.Fatalf("unexpected server: owns=%v info=%+v", c.OwnsServer(), c.ServerInfo())
	}

	apps, err := c.Apps(ctx)
	if err != nil || len(apps) != 1 || apps[0].Name != "sample-app" || apps[0].PID != 4242 ||
		len(apps[0].Sources) != 1 || apps[0].Sources[0] != "a11y" {
		t.Fatalf("Apps: %+v, %v", apps, err)
	}

	doc, err := c.Doctor(ctx, "sample-app")
	if err != nil || len(doc.Checks) == 0 || doc.Checks[0].Name != "fixture" || doc.Checks[0].Status != "ok" {
		t.Fatalf("Doctor: %+v, %v", doc, err)
	}

	roots, err := c.Tree(ctx, "tab_list", Depth(1))
	if err != nil || len(roots) != 1 || roots[0].ChildCount != 3 || len(roots[0].Children) != 3 {
		t.Fatalf("Tree(tab_list): %+v, %v", roots, err)
	}
	if !roots[0].Children[0].Has("selected") || roots[0].Children[1].Has("selected") {
		t.Errorf("states of tabs: %+v", roots[0].Children)
	}
	if roots, err = c.Tree(ctx, ""); err != nil || len(roots) != 1 || roots[0].Role != "application" {
		t.Fatalf("Tree(): %+v, %v", roots, err)
	}
	text, err := c.TreeText(ctx, "tab_list")
	if err != nil || !strings.HasPrefix(text, "tab_list #tabs\n") {
		t.Fatalf("TreeText: %q, %v", text, err)
	}

	nodes, err := c.Find(ctx, `button[name~="scan"]`)
	if err != nil || len(nodes) != 2 || nodes[0].NativeID != "scanButton" || nodes[0].Bounds == nil || nodes[0].Bounds.W != 80 {
		t.Fatalf("Find: %+v, %v", nodes, err)
	}

	n, err := c.Inspect(ctx, `*[id="scanButton"]`)
	if err != nil || n.Name != "Scan" || n.Description != "Start a full scan" || !n.Has("default") || n.Confidence != 0 {
		t.Fatalf("Inspect: %+v, %v", n, err)
	}
	if n, err = c.InspectFocused(ctx); err != nil || n.Role != "application" {
		t.Fatalf("InspectFocused: %+v, %v", n, err)
	}

	rep, err := c.SelectorFor(ctx, `button[name="Scan"]`)
	if err != nil || rep.Selector != `application[name="sample-app"] >> *[id="scanButton"]` || !rep.Unique || len(rep.Alternatives) != 2 {
		t.Fatalf("SelectorFor: %+v, %v", rep, err)
	}
	if rep, err = c.SelectorFocused(ctx); err != nil || rep.Selector != `application[name="sample-app"]` {
		t.Fatalf("SelectorFocused: %+v, %v", rep, err)
	}

	png, err := c.Screenshot(ctx, `button[name="Scan"]`)
	if err != nil || !bytes.HasPrefix(png, []byte("\x89PNG")) {
		t.Fatalf("Screenshot: %d bytes, %v", len(png), err)
	}
	if err := c.ResetFixture(ctx); err != nil {
		t.Fatalf("ResetFixture: %v", err)
	}
}

func TestFixtureLocator(t *testing.T) {
	c := startFixture(t)
	ctx := testCtx(t)

	scan := c.Locator(`button[name="Scan"]`)
	res, err := scan.Invoke(ctx)
	if err != nil || !res.OK || res.Action != "invoke" || res.Via != "semantic" || res.Target == nil || res.Target.Name != "Scan" {
		t.Fatalf("Invoke: %+v, %v", res, err)
	}

	proxy := c.Locator(`*[id="proxyCheck"]`)
	if _, err := proxy.Toggle(ctx); err != nil {
		t.Fatal(err)
	}
	if n, err := proxy.Wait(ctx, State("checked"), Timeout(time.Second)); err != nil || n.Name != "Enable proxy" {
		t.Fatalf("Wait checked: %+v, %v", n, err)
	}

	host := c.Locator(`*[id="hostInput"]`)
	if _, err := host.SetValue(ctx, "example.org"); err != nil {
		t.Fatal(err)
	}
	if res, err := host.Type(ctx, ":8080"); err != nil || res.Via != "input" {
		t.Fatalf("Type: %+v, %v", res, err)
	}
	if s, err := host.Text(ctx); err != nil || s != "example.org:8080" {
		t.Fatalf("Text: %q, %v", s, err)
	}
	if s, err := scan.Text(ctx); err != nil || s != "Scan" {
		t.Fatalf("Text of a button (its name): %q, %v", s, err)
	}

	if n, err := c.Locator(`button[name~="scan"]`).Count(ctx); err != nil || n != 2 {
		t.Fatalf("Count: %d, %v", n, err)
	}
	if n, err := c.Locator(`button[name="Nope"]`).Count(ctx); err != nil || n != 0 {
		t.Fatalf("Count of nothing: %d, %v", n, err)
	}
	if ok, err := scan.Exists(ctx); err != nil || !ok {
		t.Fatalf("Exists: %v, %v", ok, err)
	}
	if all, err := c.Locator(`dialog`).All(ctx); err != nil || len(all) != 0 {
		t.Fatalf("All of nothing: %v, %v", all, err)
	}
	if err := c.Locator("dialog").WaitGone(ctx); err != nil {
		t.Fatalf("WaitGone: %v", err)
	}
	if png, err := scan.Screenshot(ctx); err != nil || len(png) == 0 {
		t.Fatalf("Locator.Screenshot: %v", err)
	}
	group := c.Locator(`group[name="Scan settings"]`).Locator(`button[name="Scan now"]`)
	if n, err := group.Inspect(ctx); err != nil || n.NativeID != "scanNowButton" {
		t.Fatalf("chained locator %s: %+v, %v", group, n, err)
	}
}

func TestFixtureErrors(t *testing.T) {
	c := startFixture(t)
	ctx := testCtx(t)

	_, err := c.Find(ctx, `button[name="Nope"]`)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Find nothing: %v", err)
	}

	_, err = c.Inspect(ctx, "button", Timeout(0))
	var he *Error
	if !errors.As(err, &he) || he.Code != CodeAmbiguous || len(he.Candidates) != 3 || he.Status != 409 {
		t.Fatalf("ambiguous: %#v", err)
	}
	if !strings.Contains(err.Error(), `button "Scan now"`) {
		t.Errorf("the error text must list the candidates: %s", err)
	}

	_, err = c.Inspect(ctx, "button", Timeout(300*time.Millisecond))
	if !errors.Is(err, ErrTimeout) || !errors.As(err, &he) || he.Cause == nil || he.Cause.Code != CodeAmbiguous || len(he.Cause.Candidates) != 3 {
		t.Fatalf("timeout with cause ambiguous: %#v", err)
	}
	if !strings.Contains(err.Error(), "cause: ambiguous") {
		t.Errorf("the error text must carry the cause: %s", err)
	}

	_, err = c.Locator(`button[name="Reports"]`).Invoke(ctx, Timeout(0))
	if !errors.Is(err, ErrDisabled) || !errors.As(err, &he) || he.Fix == "" || !strings.Contains(err.Error(), "fix: ") {
		t.Fatalf("disabled: %v", err)
	}
	_, err = c.Locator(`button[name="Scan"]`).Expand(ctx)
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("expand a button: %v", err)
	}
	if _, err = c.Press(ctx, "enter"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("Press without a desktop: %v", err)
	}
	if _, err = c.Find(ctx, `button[name=Scan]`); !errors.Is(err, ErrUsage) {
		t.Fatalf("bad selector: %v", err)
	}
	if _, err = c.Wait(ctx, `button[name="Scan"]`, State("shiny")); !errors.Is(err, ErrUsage) {
		t.Fatalf("bad state: %v", err)
	}
	if _, err = c.Screenshot(ctx, ""); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("screen screenshot on the fixture: %v", err)
	}
	if _, err = c.Launch(ctx, "/bin/true"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("Launch on the fixture: %v", err)
	}

	// Without the token the server refuses: the SDK must have sent it.
	anon := newClient(c.URL(), "", time.Second)
	if _, err := anon.Apps(ctx); !errors.Is(err, ErrForbidden) {
		t.Fatalf("no token: %v", err)
	}
}

// Every user of the computer sees a command line, so the token goes to the
// server through its environment.
func TestStartHidesTheToken(t *testing.T) {
	const token = "kq7Zt2-Wm9xLr4Vb8NcYd3Hs"
	ctx := testCtx(t)
	c, err := Start(ctx, Options{Port: FreePort, Fixture: fixturePath(t), Token: token})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if args := strings.Join(c.server.cmd.Args, " "); strings.Contains(args, token) {
		t.Fatalf("the token is on the command line: %s", args)
	}
	if _, err := c.Apps(ctx); err != nil {
		t.Fatalf("the server did not take the token: %v", err)
	}
	anon := newClient(c.URL(), "", time.Second)
	if _, err := anon.Apps(ctx); !errors.Is(err, ErrForbidden) {
		t.Fatalf("no token: %v", err)
	}
}

func TestStartJoinsRunningServer(t *testing.T) {
	own := startFixture(t)
	ctx := testCtx(t)
	other, err := Start(ctx, Options{URL: own.URL()})
	if err != nil {
		t.Fatal(err)
	}
	if other.OwnsServer() {
		t.Fatal("Start on a port with a running guiro must join it, not start one")
	}
	if _, err := other.Apps(ctx); err != nil {
		t.Fatalf("joined client has no token (state file): %v", err)
	}
	if err := other.Close(); err != nil {
		t.Fatal(err)
	}
	if !IsRunning(ctx, own.URL()) {
		t.Fatal("closing a joined client stopped a server it did not start")
	}
	c2, err := Connect(ctx, Options{URL: own.URL()})
	if err != nil || c2.OwnsServer() {
		t.Fatalf("Connect: %v", err)
	}
	_ = c2.Close()

	// Close of the own server stops it.
	url := own.URL()
	if err := own.Close(); err != nil {
		t.Fatal(err)
	}
	if IsRunning(ctx, url) {
		t.Fatal("the own server still runs after Close")
	}
}

func TestStartPortInUse(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	_, err = Start(testCtx(t), Options{Port: port})
	if !errors.Is(err, ErrPortInUse) {
		t.Fatalf("Start on a port taken by something else: %v", err)
	}
}

func TestStartServerFails(t *testing.T) {
	bin := os.Getenv("GUIRO_BIN")
	if bin == "" {
		t.Skip("GUIRO_BIN is not set")
	}
	// A §6 error as the last stderr line becomes the cause.
	_, err := Start(testCtx(t), Options{Port: FreePort, Binary: bin, Args: []string{"--host", "0.0.0.0"}})
	var he *Error
	if !errors.As(err, &he) || he.Code != CodeServerStartFailed || he.Cause == nil || he.Cause.Code != CodeUsage {
		t.Fatalf("a server that cannot start: %#v", err)
	}
	t.Logf("as reported: %v", err)
	// Anything else: the log tail is in the error.
	_, err = Start(testCtx(t), Options{Port: FreePort, Binary: bin, Args: []string{"--no-such-flag"}})
	if !errors.As(err, &he) || he.Code != CodeServerStartFailed || !strings.Contains(err.Error(), "--no-such-flag") {
		t.Fatalf("a server that cannot start: %#v", err)
	}
	t.Logf("as reported: %v", err)
}

func TestConnectNotRunning(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	url := "http://" + ln.Addr().String()
	ln.Close()
	_, err = Connect(testCtx(t), Options{URL: url})
	if !errors.Is(err, ErrNotRunning) || !strings.Contains(err.Error(), "guiro serve") {
		t.Fatalf("Connect to nothing: %v", err)
	}
	if IsRunning(testCtx(t), url) {
		t.Fatal("IsRunning on a closed port")
	}
}

func TestProtocolMismatch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"name":"guiro","version":"9.0.0","protocol":99,"pid":1,"fixture":false}`)
	}))
	defer srv.Close()
	_, err := Connect(testCtx(t), Options{URL: srv.URL})
	if !errors.Is(err, ErrProtocolMismatch) || !strings.Contains(err.Error(), "9.0.0") {
		t.Fatalf("protocol mismatch: %v", err)
	}
	_, err = Start(testCtx(t), Options{URL: srv.URL})
	if !errors.Is(err, ErrProtocolMismatch) {
		t.Fatalf("Start on a server of another protocol: %v", err)
	}
	if !IsRunning(testCtx(t), srv.URL) {
		t.Fatal("IsRunning: a guiro answered")
	}

	notGuiro := httptest.NewServer(http.NotFoundHandler())
	defer notGuiro.Close()
	if IsRunning(testCtx(t), notGuiro.URL) {
		t.Fatal("IsRunning: something that is not guiro")
	}
}

func TestUnknownErrorCodeAndBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/apps":
			w.WriteHeader(418)
			fmt.Fprint(w, `{"error":"brand_new","message":"from a newer server","fix":"upgrade"}`)
		default:
			w.WriteHeader(502)
			fmt.Fprint(w, `<html>bad gateway</html>`)
		}
	}))
	defer srv.Close()
	c := newClient(srv.URL, "", time.Second)
	_, err := c.Apps(context.Background())
	var he *Error
	if !errors.As(err, &he) || he.Code != "brand_new" || he.Fix != "upgrade" || he.Status != 418 {
		t.Fatalf("unknown code: %#v", err)
	}
	_, err = c.Find(context.Background(), "x")
	if !errors.As(err, &he) || he.Code != CodeInternal || !strings.Contains(he.Message, "502") {
		t.Fatalf("non-JSON body: %#v", err)
	}
}

func TestOptionsResolve(t *testing.T) {
	for _, k := range []string{"GUIRO_URL", "GUIRO_PORT", "GUIRO_TOKEN", "GUIRO_TIMEOUT_MS", "GUIRO_START_TIMEOUT_MS"} {
		t.Setenv(k, "")
	}
	r, err := (&Options{}).resolve()
	if err != nil || r.url != "http://127.0.0.1:7357" || r.timeout != 5*time.Second || r.startTO != 10*time.Second {
		t.Fatalf("defaults: %+v, %v", r, err)
	}
	t.Setenv("GUIRO_PORT", "7400")
	if r, _ = (&Options{}).resolve(); r.url != "http://127.0.0.1:7400" || r.port != 7400 {
		t.Fatalf("GUIRO_PORT: %+v", r)
	}
	t.Setenv("GUIRO_URL", "http://localhost:7500/")
	t.Setenv("GUIRO_TOKEN", "envtoken")
	t.Setenv("GUIRO_TIMEOUT_MS", "250")
	if r, _ = (&Options{}).resolve(); r.url != "http://localhost:7500" || r.port != 7500 || r.token != "envtoken" || r.timeout != 250*time.Millisecond {
		t.Fatalf("GUIRO_URL wins over GUIRO_PORT: %+v", r)
	}
	if r, _ = (&Options{Port: 7600, Token: "t", Timeout: time.Second}).resolve(); r.url != "http://127.0.0.1:7600" || r.token != "t" || r.timeout != time.Second {
		t.Fatalf("arguments win: %+v", r)
	}
	if r, _ = (&Options{Port: FreePort}).resolve(); !r.freePort {
		t.Fatalf("FreePort: %+v", r)
	}
	t.Setenv("GUIRO_URL", "")
	t.Setenv("GUIRO_PORT", "0")
	if r, _ = (&Options{}).resolve(); !r.freePort {
		t.Fatalf("GUIRO_PORT=0: %+v", r)
	}
	t.Setenv("GUIRO_TIMEOUT_MS", "soon")
	if _, err = (&Options{}).resolve(); !errors.Is(err, ErrUsage) {
		t.Fatalf("bad GUIRO_TIMEOUT_MS: %v", err)
	}
}

func TestErrorText(t *testing.T) {
	e := &Error{Code: CodeTimeout, Message: "waited 300 ms", Fix: "raise the timeout",
		Cause: &Error{Code: CodeAmbiguous, Message: "3 matches", Candidates: []string{"a > b", "a > c"}}}
	want := "timeout: waited 300 ms\n  fix: raise the timeout\n  cause: ambiguous: 3 matches\n    candidates:\n      a > b\n      a > c"
	if e.Error() != want {
		t.Fatalf("got\n%s\nwant\n%s", e.Error(), want)
	}
	if errors.Is(e, ErrAmbiguous) || !errors.Is(e, ErrTimeout) {
		t.Fatal("errors.Is matches the code of the error itself, not of its cause")
	}
	wrapped := fmt.Errorf("step 3: %w", e)
	if !errors.Is(wrapped, ErrTimeout) {
		t.Fatal("errors.Is through fmt.Errorf %w")
	}
}

func TestNodeText(t *testing.T) {
	var withEmpty, without Node
	if err := withEmpty.UnmarshalJSON([]byte(`{"role":"text","name":"Host","value":""}`)); err != nil {
		t.Fatal(err)
	}
	if err := without.UnmarshalJSON([]byte(`{"role":"button","name":"Scan"}`)); err != nil {
		t.Fatal(err)
	}
	if withEmpty.Text() != "" || without.Text() != "Scan" {
		t.Fatalf("Text: %q %q", withEmpty.Text(), without.Text())
	}
}

func TestVersionFile(t *testing.T) {
	data, err := os.ReadFile("GUIRO_VERSION")
	if err != nil {
		t.Fatal(err)
	}
	if v := strings.TrimSpace(string(data)); v != Version {
		t.Fatalf("GUIRO_VERSION %q, Version %q", v, Version)
	}
	if len(checksums) > 0 && checksumsVersion != Version {
		t.Fatalf("checksums_gen.go is for guiro %q, the SDK for %q: run go generate", checksumsVersion, Version)
	}
}
