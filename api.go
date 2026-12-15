package guiro

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Option changes one call: guiro.Timeout(d), guiro.NoFallback(), ... An
// option a call does not use is ignored.
type Option func(*callOpts)

type callOpts struct {
	timeout     *time.Duration
	noFallback  bool
	button      string
	count       int
	state       string
	depth       *int
	all         bool
	source      string
	args        []string
	env         map[string]string
	cwd         string
	probe       string
	cdp         bool
	server      *Options
	marks       *bool
	fps         int
	maxDuration time.Duration
}

func collect(opts []Option) *callOpts {
	o := &callOpts{}
	for _, f := range opts {
		if f != nil {
			f(o)
		}
	}
	return o
}

// Timeout sets the auto-wait of the call (the server's timeout_ms); 0 is one
// attempt that fails at once. The default comes from Options.Timeout.
func Timeout(d time.Duration) Option { return func(o *callOpts) { o.timeout = &d } }

// NoFallback allows only the semantic way of an action (accessibility API),
// not in-process events or OS input (contracts.md §4).
func NoFallback() Option { return func(o *callOpts) { o.noFallback = true } }

// Button sets the mouse button of Click: "left" (default), "right", "middle".
func Button(b string) Option { return func(o *callOpts) { o.button = b } }

// Clicks sets how many times Click clicks (2 is a double click).
func Clicks(n int) Option { return func(o *callOpts) { o.count = n } }

// State makes Wait wait for a state of the element, e.g. "checked",
// "enabled", "focused" (contracts.md §1).
func State(s string) Option { return func(o *callOpts) { o.state = s } }

// Depth limits how many levels Tree returns.
func Depth(n int) Option { return func(o *callOpts) { o.depth = &n } }

// All makes Tree include offscreen and invisible elements.
func All() Option { return func(o *callOpts) { o.all = true } }

// Source limits Tree to one source: "a11y", "probe", "cdp" or "vision".
func Source(s string) Option { return func(o *callOpts) { o.source = s } }

// Args are the arguments of a launched command.
func Args(args ...string) Option { return func(o *callOpts) { o.args = append(o.args, args...) } }

// Env adds variables to the environment of a launched command.
func Env(env map[string]string) Option {
	return func(o *callOpts) {
		if o.env == nil {
			o.env = map[string]string{}
		}
		for k, v := range env {
			o.env[k] = v
		}
	}
}

// Dir is the working directory of a launched command.
func Dir(cwd string) Option { return func(o *callOpts) { o.cwd = cwd } }

// Probe selects the in-process probe of Launch: "auto" (default), "qt5",
// "qt6" or "none".
func Probe(p string) Option { return func(o *callOpts) { o.probe = p } }

// CDP launches the command with the Chrome DevTools Protocol enabled.
func CDP() Option { return func(o *callOpts) { o.cdp = true } }

// Using gives the top-level guiro.Launch the Options of its server.
func Using(opts Options) Option { return func(o *callOpts) { o.server = &opts } }

func (c *Client) waitOf(o *callOpts) time.Duration {
	if o.timeout != nil {
		return *o.timeout
	}
	return c.timeout
}

// Health asks GET /v1/health.
func (c *Client) Health(ctx context.Context) (*Health, error) {
	var h Health
	if err := c.call(ctx, http.MethodGet, "/v1/health", nil, &h, 0); err != nil {
		return nil, err
	}
	return &h, nil
}

// Apps lists the applications on the desktop.
func (c *Client) Apps(ctx context.Context) ([]Node, error) {
	var out struct {
		Apps []Node `json:"apps"`
	}
	if err := c.call(ctx, http.MethodGet, "/v1/apps", nil, &out, 0); err != nil {
		return nil, err
	}
	return out.Apps, nil
}

// Doctor checks the environment; app, if not empty, also checks what is
// available for that application.
func (c *Client) Doctor(ctx context.Context, app string) (*DoctorReport, error) {
	path := "/v1/doctor"
	if app != "" {
		path += "?app=" + url.QueryEscape(app)
	}
	var out DoctorReport
	if err := c.call(ctx, http.MethodGet, path, nil, &out, 0); err != nil {
		return nil, err
	}
	return &out, nil
}

type launchReply struct {
	PID     int      `json:"pid"`
	App     Node     `json:"app"`
	Sources []string `json:"sources"`
	Log     string   `json:"log"`
}

// Launch runs a command and waits until its application is in the tree
// (default 10 s, guiro.Timeout changes it). Options: Args, Env, Dir, Probe,
// CDP, Timeout. Close closes the application; Client.Close closes every
// application the client launched.
func (c *Client) Launch(ctx context.Context, command string, opts ...Option) (*App, error) {
	o := collect(opts)
	body := map[string]any{"command": command}
	if len(o.args) > 0 {
		body["args"] = o.args
	}
	if len(o.env) > 0 {
		body["env"] = o.env
	}
	if o.cwd != "" {
		body["cwd"] = o.cwd
	}
	if o.probe != "" {
		body["probe"] = o.probe
	}
	if o.cdp {
		body["cdp"] = true
	}
	wait := 10 * time.Second
	if o.timeout != nil {
		wait = *o.timeout
		body["timeout_ms"] = ms(wait)
	}
	var out launchReply
	if err := c.call(ctx, http.MethodPost, "/v1/launch", body, &out, wait); err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.launched[out.PID] = true
	c.mu.Unlock()
	return &App{PID: out.PID, Name: out.App.Name, Node: out.App, Sources: out.Sources, Log: out.Log, client: c}, nil
}

type closeReply struct {
	OK     bool `json:"ok"`
	Killed bool `json:"killed"`
}

func (c *Client) closeApp(ctx context.Context, pid int) (*closeReply, error) {
	var out closeReply
	err := c.call(ctx, http.MethodPost, "/v1/close", map[string]any{"pid": pid}, &out, 5*time.Second)
	if err == nil || errors.Is(err, ErrNotFound) {
		c.mu.Lock()
		delete(c.launched, pid)
		c.mu.Unlock()
	}
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// Tree returns the element tree under selector (the whole desktop if it is
// empty): one node per root. Options: Depth, All, Source.
func (c *Client) Tree(ctx context.Context, selector string, opts ...Option) ([]Node, error) {
	var raw []byte
	if err := c.call(ctx, http.MethodPost, "/v1/tree", treeBody(selector, "json", collect(opts)), &raw, 0); err != nil {
		return nil, err
	}
	return decodeRoots(raw)
}

// TreeText returns the tree under selector as text (contracts.md §5), the
// form an AI reads best.
func (c *Client) TreeText(ctx context.Context, selector string, opts ...Option) (string, error) {
	var out struct {
		Text string `json:"text"`
	}
	if err := c.call(ctx, http.MethodPost, "/v1/tree", treeBody(selector, "text", collect(opts)), &out, 0); err != nil {
		return "", err
	}
	return out.Text, nil
}

func treeBody(selector, format string, o *callOpts) map[string]any {
	body := map[string]any{"format": format}
	if selector != "" {
		body["selector"] = selector
	}
	if o.depth != nil {
		body["depth"] = *o.depth
	}
	if o.all {
		body["all"] = true
	}
	if o.source != "" {
		body["source"] = o.source
	}
	return body
}

// Find returns every element matching selector, in document order. Nothing
// matching is ErrNotFound. By default Find does not wait; guiro.Timeout(d)
// waits for at least one match.
func (c *Client) Find(ctx context.Context, selector string, opts ...Option) ([]Node, error) {
	o := collect(opts)
	body := map[string]any{"selector": selector}
	var wait time.Duration
	if o.timeout != nil {
		wait = *o.timeout
		body["timeout_ms"] = ms(wait)
	}
	var out struct {
		Nodes []Node `json:"nodes"`
	}
	if err := c.call(ctx, http.MethodPost, "/v1/find", body, &out, wait); err != nil {
		return nil, err
	}
	return out.Nodes, nil
}

// Inspect returns the one element matching selector, waiting for it.
func (c *Client) Inspect(ctx context.Context, selector string, opts ...Option) (*Node, error) {
	return c.inspect(ctx, map[string]any{"selector": selector}, collect(opts))
}

// InspectAt returns the element at a screen point.
func (c *Client) InspectAt(ctx context.Context, x, y int, opts ...Option) (*Node, error) {
	return c.inspect(ctx, map[string]any{"at": map[string]int{"x": x, "y": y}}, collect(opts))
}

// InspectFocused returns the element with the keyboard focus.
func (c *Client) InspectFocused(ctx context.Context, opts ...Option) (*Node, error) {
	return c.inspect(ctx, map[string]any{"focused": true}, collect(opts))
}

func (c *Client) inspect(ctx context.Context, body map[string]any, o *callOpts) (*Node, error) {
	wait := c.waitOf(o)
	body["timeout_ms"] = ms(wait)
	var n Node
	if err := c.call(ctx, http.MethodPost, "/v1/inspect", body, &n, wait); err != nil {
		return nil, err
	}
	return &n, nil
}

// Wait waits until exactly one element matches selector (and has the
// State, if given) and returns it.
func (c *Client) Wait(ctx context.Context, selector string, opts ...Option) (*Node, error) {
	o := collect(opts)
	wait := c.waitOf(o)
	body := map[string]any{"selector": selector, "timeout_ms": ms(wait)}
	if o.state != "" {
		body["state"] = o.state
	}
	var n Node
	if err := c.call(ctx, http.MethodPost, "/v1/wait", body, &n, wait); err != nil {
		return nil, err
	}
	return &n, nil
}

// WaitGone waits until nothing matches selector.
func (c *Client) WaitGone(ctx context.Context, selector string, opts ...Option) error {
	wait := c.waitOf(collect(opts))
	body := map[string]any{"selector": selector, "gone": true, "timeout_ms": ms(wait)}
	return c.call(ctx, http.MethodPost, "/v1/wait", body, nil, wait)
}

// Screenshot returns a PNG of the one element matching selector, or of the
// whole screen if selector is empty.
func (c *Client) Screenshot(ctx context.Context, selector string, opts ...Option) ([]byte, error) {
	body := map[string]any{}
	if selector == "" {
		body["screen"] = true
	} else {
		body["selector"] = selector
	}
	return c.screenshot(ctx, body, collect(opts))
}

// ScreenshotApp returns a PNG of the windows of the application named app
// (an application node itself usually has no bounds to cut out).
func (c *Client) ScreenshotApp(ctx context.Context, app string, opts ...Option) ([]byte, error) {
	return c.screenshot(ctx, map[string]any{"app": app}, collect(opts))
}

func (c *Client) screenshot(ctx context.Context, body map[string]any, o *callOpts) ([]byte, error) {
	wait := c.waitOf(o)
	body["timeout_ms"] = ms(wait)
	if o.marks != nil && *o.marks {
		if err := c.requireFeature("marks", "a screenshot with marks"); err != nil {
			return nil, err
		}
		body["marks"] = true
	}
	var png []byte
	if err := c.call(ctx, http.MethodPost, "/v1/screenshot", body, &png, wait); err != nil {
		return nil, err
	}
	return png, nil
}

// SelectorFor proposes the most stable selector of the one element
// matching selector (contracts.md §10.3 /v1/selector).
func (c *Client) SelectorFor(ctx context.Context, selector string, opts ...Option) (*SelectorReport, error) {
	return c.selectorFor(ctx, map[string]any{"selector": selector}, collect(opts))
}

// SelectorAt proposes a selector for the element at a screen point.
func (c *Client) SelectorAt(ctx context.Context, x, y int, opts ...Option) (*SelectorReport, error) {
	return c.selectorFor(ctx, map[string]any{"at": map[string]int{"x": x, "y": y}}, collect(opts))
}

// SelectorFocused proposes a selector for the element with the focus.
func (c *Client) SelectorFocused(ctx context.Context, opts ...Option) (*SelectorReport, error) {
	return c.selectorFor(ctx, map[string]any{"focused": true}, collect(opts))
}

func (c *Client) selectorFor(ctx context.Context, body map[string]any, o *callOpts) (*SelectorReport, error) {
	var wait time.Duration
	if o.timeout != nil {
		wait = *o.timeout
		body["timeout_ms"] = ms(wait)
	}
	var out SelectorReport
	if err := c.call(ctx, http.MethodPost, "/v1/selector", body, &out, wait); err != nil {
		return nil, err
	}
	return &out, nil
}

// Type types text into the element with the focus.
func (c *Client) Type(ctx context.Context, text string, opts ...Option) (*ActionResult, error) {
	return c.act(ctx, "type", "", map[string]any{"text": text}, collect(opts))
}

// Press presses a key chord in the element with the focus: "enter",
// "ctrl+s", "alt+f4".
func (c *Client) Press(ctx context.Context, chord string, opts ...Option) (*ActionResult, error) {
	return c.act(ctx, "key", "", map[string]any{"chord": chord}, collect(opts))
}

// ClickAt clicks at a screen point. Options: Button, Clicks.
func (c *Client) ClickAt(ctx context.Context, x, y int, opts ...Option) (*ActionResult, error) {
	o := collect(opts)
	return c.act(ctx, "click", "", clickArgs(o, map[string]any{"at": map[string]int{"x": x, "y": y}}), o)
}

func clickArgs(o *callOpts, body map[string]any) map[string]any {
	if o.button != "" {
		body["button"] = o.button
	}
	if o.count > 0 {
		body["count"] = o.count
	}
	return body
}

// ResetFixture brings the recorded tree of a `--fixture` server back to its
// start (tests of the SDK itself).
func (c *Client) ResetFixture(ctx context.Context) error {
	return c.call(ctx, http.MethodPost, "/v1/fixture/reset", nil, nil, 0)
}

// Locator returns a lazy handle on the elements matching selector; nothing
// is looked up until a method is called.
func (c *Client) Locator(selector string) *Locator {
	return &Locator{client: c, selector: selector}
}

func (c *Client) act(ctx context.Context, action, selector string, extra map[string]any, o *callOpts) (*ActionResult, error) {
	wait := c.waitOf(o)
	body := map[string]any{"action": action, "timeout_ms": ms(wait)}
	if selector != "" {
		body["selector"] = selector
	}
	for k, v := range extra {
		body[k] = v
	}
	if o.noFallback {
		body["no_fallback"] = true
	}
	var out ActionResult
	if err := c.call(ctx, http.MethodPost, "/v1/act", body, &out, wait); err != nil {
		return nil, err
	}
	return &out, nil
}

// App is an application launched through guiro.
type App struct {
	// PID of the launched process.
	PID int
	// Name of the application in the tree.
	Name string
	// Node is the application node as it appeared.
	Node Node
	// Sources the server reads the application from.
	Sources []string
	// Log is the file the application's output goes to.
	Log string

	client     *Client
	ownsClient bool
}

// Client is the client the application was launched with.
func (a *App) Client() *Client { return a.client }

// Selector is the selector of the application: application[pid="N"].
func (a *App) Selector() string { return fmt.Sprintf(`application[pid="%d"]`, a.PID) }

// Locator returns a lazy handle on elements of this application:
// application[pid="N"] >> selector.
func (a *App) Locator(selector string) *Locator {
	return a.client.Locator(a.Selector() + " >> " + selector)
}

// Tree returns the element tree of the application.
func (a *App) Tree(ctx context.Context, opts ...Option) ([]Node, error) {
	return a.client.Tree(ctx, a.Selector(), opts...)
}

// TreeText returns the tree of the application as text (§5).
func (a *App) TreeText(ctx context.Context, opts ...Option) (string, error) {
	return a.client.TreeText(ctx, a.Selector(), opts...)
}

// Screenshot returns a PNG of the application's windows.
func (a *App) Screenshot(ctx context.Context, opts ...Option) ([]byte, error) {
	return a.client.ScreenshotApp(ctx, a.Name, opts...)
}

// Close closes the application (politely, killing it after 5 s). An App
// from the top-level guiro.Launch also closes its server, if it started
// one. Closing an application that is already gone is not an error.
func (a *App) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err := a.client.closeApp(ctx, a.PID)
	if errors.Is(err, ErrNotFound) {
		err = nil
	}
	if a.ownsClient {
		err = errors.Join(err, a.client.Close())
	}
	return err
}

// Launch starts or joins a server (Start, with the Options given by
// guiro.Using) and launches command in it. The App owns that client:
// app.Close() closes the application and the server, if Start started it.
// For a short script with no test fixture around it.
func Launch(ctx context.Context, command string, opts ...Option) (*App, error) {
	o := collect(opts)
	var so Options
	if o.server != nil {
		so = *o.server
	}
	c, err := Start(ctx, so)
	if err != nil {
		return nil, err
	}
	app, err := c.Launch(ctx, command, opts...)
	if err != nil {
		_ = c.Close()
		return nil, err
	}
	app.ownsClient = true
	return app, nil
}

// Locator is a lazy handle on the elements matching a selector: the
// selector is resolved again on every call, with auto-wait (contracts.md
// §10.4). Actions need exactly one match.
type Locator struct {
	client   *Client
	selector string
}

// Selector is the full selector of the locator.
func (l *Locator) Selector() string { return l.selector }

// Locator narrows the locator: "<this> >> selector".
func (l *Locator) Locator(selector string) *Locator {
	return &Locator{client: l.client, selector: l.selector + " >> " + selector}
}

func (l *Locator) String() string { return l.selector }

func (l *Locator) act(ctx context.Context, action string, extra map[string]any, opts []Option) (*ActionResult, error) {
	return l.client.act(ctx, action, l.selector, extra, collect(opts))
}

// Invoke runs the default action of the element (presses a button).
func (l *Locator) Invoke(ctx context.Context, opts ...Option) (*ActionResult, error) {
	return l.act(ctx, "invoke", nil, opts)
}

// Click clicks the element. Options: Button, Clicks, Timeout, NoFallback.
func (l *Locator) Click(ctx context.Context, opts ...Option) (*ActionResult, error) {
	return l.act(ctx, "click", clickArgs(collect(opts), map[string]any{}), opts)
}

// Type types text into the element.
func (l *Locator) Type(ctx context.Context, text string, opts ...Option) (*ActionResult, error) {
	return l.act(ctx, "type", map[string]any{"text": text}, opts)
}

// Press presses a key chord in the element: "enter", "ctrl+a".
func (l *Locator) Press(ctx context.Context, chord string, opts ...Option) (*ActionResult, error) {
	return l.act(ctx, "key", map[string]any{"chord": chord}, opts)
}

// SetValue sets the value of the element (a text field, a slider).
func (l *Locator) SetValue(ctx context.Context, value string, opts ...Option) (*ActionResult, error) {
	return l.act(ctx, "set_value", map[string]any{"value": value}, opts)
}

// Toggle toggles a check box or a toggle button.
func (l *Locator) Toggle(ctx context.Context, opts ...Option) (*ActionResult, error) {
	return l.act(ctx, "toggle", nil, opts)
}

// Focus moves the keyboard focus to the element.
func (l *Locator) Focus(ctx context.Context, opts ...Option) (*ActionResult, error) {
	return l.act(ctx, "focus", nil, opts)
}

// Select selects the element (a tab, a list item).
func (l *Locator) Select(ctx context.Context, opts ...Option) (*ActionResult, error) {
	return l.act(ctx, "select", nil, opts)
}

// Expand expands the element (a tree item, a combo box).
func (l *Locator) Expand(ctx context.Context, opts ...Option) (*ActionResult, error) {
	return l.act(ctx, "expand", nil, opts)
}

// Collapse collapses the element.
func (l *Locator) Collapse(ctx context.Context, opts ...Option) (*ActionResult, error) {
	return l.act(ctx, "collapse", nil, opts)
}

// ScrollIntoView scrolls the element into view.
func (l *Locator) ScrollIntoView(ctx context.Context, opts ...Option) (*ActionResult, error) {
	return l.act(ctx, "scroll_into_view", nil, opts)
}

// Wait waits for exactly one match (with the State, if given) and returns it.
func (l *Locator) Wait(ctx context.Context, opts ...Option) (*Node, error) {
	return l.client.Wait(ctx, l.selector, opts...)
}

// WaitGone waits until nothing matches.
func (l *Locator) WaitGone(ctx context.Context, opts ...Option) error {
	return l.client.WaitGone(ctx, l.selector, opts...)
}

// Exists reports whether anything matches now, without waiting.
func (l *Locator) Exists(ctx context.Context) (bool, error) {
	n, err := l.Count(ctx)
	return n > 0, err
}

// Count is the number of matches now, without waiting.
func (l *Locator) Count(ctx context.Context) (int, error) {
	nodes, err := l.client.Find(ctx, l.selector, Timeout(0))
	if errors.Is(err, ErrNotFound) {
		return 0, nil
	}
	return len(nodes), err
}

// All returns every match now, without waiting (none is an empty slice).
func (l *Locator) All(ctx context.Context) ([]Node, error) {
	nodes, err := l.client.Find(ctx, l.selector, Timeout(0))
	if errors.Is(err, ErrNotFound) {
		return []Node{}, nil
	}
	return nodes, err
}

// Inspect waits for the one match and returns it.
func (l *Locator) Inspect(ctx context.Context, opts ...Option) (*Node, error) {
	return l.client.Inspect(ctx, l.selector, opts...)
}

// Text is the value of the one match, or its name if it has no value.
func (l *Locator) Text(ctx context.Context, opts ...Option) (string, error) {
	n, err := l.Inspect(ctx, opts...)
	if err != nil {
		return "", err
	}
	return n.Text(), nil
}

// Screenshot returns a PNG of the one match.
func (l *Locator) Screenshot(ctx context.Context, opts ...Option) ([]byte, error) {
	return l.client.Screenshot(ctx, l.selector, opts...)
}

// decodeRoots accepts the one-root object or the array of roots of
// POST /v1/tree.
func decodeRoots(raw []byte) ([]Node, error) {
	s := strings.TrimSpace(string(raw))
	if strings.HasPrefix(s, "[") {
		var nodes []Node
		if err := jsonUnmarshal(raw, &nodes); err != nil {
			return nil, err
		}
		return nodes, nil
	}
	var n Node
	if err := jsonUnmarshal(raw, &n); err != nil {
		return nil, err
	}
	return []Node{n}, nil
}
