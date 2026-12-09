// Package examples shows a `go test` suite written against hangui.
//
// It runs on the recorded tree in testdata/sample-app.json (`hangui serve
// --fixture`), so it needs no desktop: on a machine without hangui the first
// run downloads the binary (messages on stderr), the next ones take it from
// the cache.
package examples

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/insigmo/hangui-go"
	"github.com/insigmo/hangui-go/hanguitest"
)

// One server for the package, on a free port, closed after the last test.
func TestMain(m *testing.M) {
	fixture, err := filepath.Abs(filepath.Join("testdata", "sample-app.json"))
	if err != nil {
		panic(err)
	}
	os.Exit(hanguitest.Main(m, hangui.Options{Port: hangui.FreePort, Fixture: fixture}))
}

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return c
}

// reset gives each test the recorded tree as it was, and keeps a
// screenshot and the tree of the application if the test fails.
func reset(t *testing.T) *hangui.Client {
	c := hanguitest.Start(t)
	if err := c.ResetFixture(ctx(t)); err != nil {
		t.Fatal(err)
	}
	hanguitest.OnFailure(t, c, "sample-app")
	return c
}

func TestScanButton(t *testing.T) {
	c := reset(t)
	res, err := c.Locator(`application[name="sample-app"] >> button[name="Scan"]`).Invoke(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	if res.Via != "semantic" {
		t.Errorf("Scan was pressed via %s, want the accessibility API", res.Via)
	}
}

func TestProxySettings(t *testing.T) {
	c := reset(t)
	proxy := c.Locator(`*[id="proxyCheck"]`)
	if _, err := proxy.Toggle(ctx(t)); err != nil {
		t.Fatal(err)
	}
	if _, err := proxy.Wait(ctx(t), hangui.State("checked")); err != nil {
		t.Fatal(err)
	}

	host := c.Locator(`*[id="hostInput"]`)
	if _, err := host.SetValue(ctx(t), "proxy.example.org"); err != nil {
		t.Fatal(err)
	}
	if _, err := host.Type(ctx(t), ":3128"); err != nil {
		t.Fatal(err)
	}
	got, err := host.Text(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	if got != "proxy.example.org:3128" {
		t.Fatalf("host field holds %q", got)
	}
}

func TestDisabledReportsButton(t *testing.T) {
	c := reset(t)
	_, err := c.Locator(`button[name="Reports"]`).Invoke(ctx(t), hangui.Timeout(0))
	if !errors.Is(err, hangui.ErrDisabled) {
		t.Fatalf("Reports should be disabled, got %v", err)
	}
}

func TestSelectorAdvice(t *testing.T) {
	c := reset(t)
	rep, err := c.SelectorFor(ctx(t), `button[name="Scan"]`)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Unique {
		t.Fatalf("%s is not unique", rep.Selector)
	}
	t.Logf("stable selector: %s", rep.Selector)
}
