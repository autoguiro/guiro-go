// Package hangui is the Go client for hangui, a tool that reads and drives
// desktop GUI applications through the accessibility APIs of the OS.
//
// The SDK talks to hangui only over its local HTTP API (`hangui serve`,
// contracts.md §10 of the hangui repository); the SDK contract it follows is
// contracts.md §11. A test either connects to a running server or starts its
// own, finding or downloading the hangui binary first (§11.6):
//
//	c, err := hangui.Start(ctx, hangui.Options{})
//	if err != nil { ... }
//	defer c.Close()
//	app, err := c.Launch(ctx, "kesl-gui")
//	if err != nil { ... }
//	defer app.Close()
//	_, err = app.Locator(`button[name="Scan"]`).Invoke(ctx)
//
// Elements are addressed by selectors only (contracts.md §3); every action
// waits for its element on the server side (§10.4), so tests need no sleeps.
//
// For `go test`, the subpackage hanguitest wires the server and launched
// applications to t.Cleanup and saves a screenshot and the element tree of a
// failed test.
package hangui

// Version is the hangui release this SDK is built for (the HANGUI_VERSION
// file). The SDK downloads the hangui binary of exactly this version (§11.6).
const Version = "0.1.0"

// Protocol is the version of the HTTP API this SDK speaks; a server that
// reports another protocol in GET /v1/health is refused with
// ErrProtocolMismatch.
const Protocol = 1
