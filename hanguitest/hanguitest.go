// Package hanguitest wires hangui into `go test`: a server per test or per
// package, applications closed at the end of each test, and a screenshot and
// the element tree of a failed test kept for whoever fixes it.
//
// A server per test:
//
//	func TestScan(t *testing.T) {
//		c := hanguitest.Start(t)
//		app := hanguitest.Launch(t, c, "kesl-gui")
//		if _, err := app.Locator(`button[name="Scan"]`).Invoke(ctx); err != nil {
//			t.Fatal(err)
//		}
//	}
//
// A server per package: call Main from TestMain; Start then returns that
// server's client.
//
//	func TestMain(m *testing.M) { os.Exit(hanguitest.Main(m)) }
//
// Settings are the flags -hangui.url, -hangui.port, -hangui.token,
// -hangui.bin, -hangui.fixture and -hangui.timeout, then the environment of
// contracts.md §11.1 (HANGUI_URL, HANGUI_PORT, HANGUI_TOKEN, HANGUI_BIN,
// HANGUI_TIMEOUT_MS). If a hangui server already runs on the port, the tests
// use it and leave it running.
package hanguitest

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/insigmo/hangui-go"
)

var (
	flagURL     = flag.String("hangui.url", "", "URL of the hangui server (HANGUI_URL)")
	flagPort    = flag.Int("hangui.port", 0, "port of the hangui server on 127.0.0.1; -1 = a new server on a free port (HANGUI_PORT)")
	flagToken   = flag.String("hangui.token", "", "token of the hangui server (HANGUI_TOKEN)")
	flagBin     = flag.String("hangui.bin", "", "path of the hangui binary (HANGUI_BIN)")
	flagFixture = flag.String("hangui.fixture", "", "run the started server on a recorded tree (hangui serve --fixture)")
	flagTimeout = flag.Duration("hangui.timeout", 0, "default auto-wait of actions (HANGUI_TIMEOUT_MS)")
)

var (
	shared   *hangui.Client
	sharedMu sync.Mutex
)

// Options returns the Options given by the -hangui.* flags; empty fields
// fall back to the environment inside the SDK.
func Options() hangui.Options {
	if !flag.Parsed() {
		flag.Parse()
	}
	return hangui.Options{
		URL:     *flagURL,
		Port:    *flagPort,
		Token:   *flagToken,
		Binary:  *flagBin,
		Fixture: *flagFixture,
		Timeout: *flagTimeout,
	}
}

func merge(opts []hangui.Options) hangui.Options {
	o := Options()
	for _, x := range opts {
		if x.URL != "" {
			o.URL = x.URL
		}
		if x.Port != 0 {
			o.Port = x.Port
		}
		if x.Token != "" {
			o.Token = x.Token
		}
		if x.Binary != "" {
			o.Binary = x.Binary
		}
		if x.Fixture != "" {
			o.Fixture = x.Fixture
		}
		if len(x.Args) > 0 {
			o.Args = x.Args
		}
		if x.Timeout != 0 {
			o.Timeout = x.Timeout
		}
		if x.StartTimeout != 0 {
			o.StartTimeout = x.StartTimeout
		}
		if x.Log != nil {
			o.Log = x.Log
		}
	}
	return o
}

// Main starts (or joins) one server for the whole package, runs the tests
// and closes it. Use it from TestMain: os.Exit(hanguitest.Main(m)).
func Main(m *testing.M, opts ...hangui.Options) int {
	o := merge(opts)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	c, err := hangui.Start(ctx, o)
	cancel()
	if err != nil {
		fmt.Fprintln(os.Stderr, "hanguitest: cannot start hangui:", err)
		return 1
	}
	sharedMu.Lock()
	shared = c
	sharedMu.Unlock()
	code := m.Run()
	sharedMu.Lock()
	shared = nil
	sharedMu.Unlock()
	if err := c.Close(); err != nil {
		fmt.Fprintln(os.Stderr, "hanguitest: closing hangui:", err)
	}
	return code
}

// Start returns a client for the test: the package's server if Main
// started one, otherwise a server started (or joined) for this test and
// closed by t.Cleanup. It fails the test if hangui cannot be reached.
func Start(t testing.TB, opts ...hangui.Options) *hangui.Client {
	t.Helper()
	sharedMu.Lock()
	c := shared
	sharedMu.Unlock()
	if c != nil && len(opts) == 0 {
		return c
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	c, err := hangui.Start(ctx, merge(opts))
	if err != nil {
		t.Fatalf("hanguitest: cannot start hangui: %v", err)
	}
	t.Cleanup(func() {
		if err := c.Close(); err != nil {
			t.Errorf("hanguitest: closing hangui: %v", err)
		}
	})
	return c
}

// Launch launches command through c and closes the application by
// t.Cleanup. If the test has failed by then, a screenshot and the text tree
// of the application are saved first and their paths logged. Options are
// those of Client.Launch (hangui.Args, hangui.Env, ...).
func Launch(t testing.TB, c *hangui.Client, command string, opts ...hangui.Option) *hangui.App {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	app, err := c.Launch(ctx, command, opts...)
	if err != nil {
		t.Fatalf("hanguitest: cannot launch %s: %v", command, err)
	}
	t.Cleanup(func() {
		if t.Failed() {
			saveArtifacts(t, c, app.Name, app.Selector())
		}
		if err := app.Close(); err != nil {
			t.Errorf("hanguitest: closing %s (pid %d): %v", command, app.PID, err)
		}
	})
	return app
}

// OnFailure registers a t.Cleanup that saves a screenshot and the text tree
// of the application named app (the whole screen and desktop if empty) when
// the test has failed. Use it for applications the test did not launch
// through Launch.
func OnFailure(t testing.TB, c *hangui.Client, app string) {
	t.Helper()
	t.Cleanup(func() {
		if t.Failed() {
			SaveArtifacts(t, c, app)
		}
	})
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// SaveArtifacts writes screenshot.png and tree.txt of the application named
// app (the whole screen and desktop if empty) into a new directory, logs
// its path and returns it. The directory is under HANGUI_ARTIFACTS_DIR if
// set, otherwise under the OS temp directory; it is not removed with the
// test (t.TempDir would be), so the files outlive the run.
func SaveArtifacts(t testing.TB, c *hangui.Client, app string) string {
	t.Helper()
	selector := ""
	if app != "" {
		selector = `application[name="` + app + `"]`
	}
	return saveArtifacts(t, c, app, selector)
}

func saveArtifacts(t testing.TB, c *hangui.Client, app, selector string) string {
	t.Helper()
	base := os.Getenv("HANGUI_ARTIFACTS_DIR")
	if base == "" {
		base = filepath.Join(os.TempDir(), "hangui-artifacts")
	}
	if err := os.MkdirAll(base, 0o755); err != nil {
		t.Logf("hanguitest: cannot save artifacts: %v", err)
		return ""
	}
	dir, err := os.MkdirTemp(base, unsafeName.ReplaceAllString(t.Name(), "_")+"-")
	if err != nil {
		t.Logf("hanguitest: cannot save artifacts: %v", err)
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var png []byte
	if app != "" {
		png, err = c.ScreenshotApp(ctx, app, hangui.Timeout(0))
	} else {
		png, err = c.Screenshot(ctx, "", hangui.Timeout(0))
	}
	if err != nil {
		t.Logf("hanguitest: no screenshot of %q: %v", app, err)
	} else if err := os.WriteFile(filepath.Join(dir, "screenshot.png"), png, 0o644); err != nil {
		t.Logf("hanguitest: %v", err)
	}
	if text, err := c.TreeText(ctx, selector); err != nil {
		t.Logf("hanguitest: no tree of %q: %v", selector, err)
	} else if err := os.WriteFile(filepath.Join(dir, "tree.txt"), []byte(text), 0o644); err != nil {
		t.Logf("hanguitest: %v", err)
	}
	t.Logf("hanguitest: screenshot and tree saved in %s", dir)
	return dir
}
