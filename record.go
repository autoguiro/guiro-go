package guiro

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

// recordStopWait is how long Stop waits for the server to end the encoder
// and send the file.
const recordStopWait = 60 * time.Second

// Marks makes Screenshot, ScreenshotApp and the recording calls draw the
// last action (a circle for a click, a frame for an action on an element,
// a plaque for keys) into the picture. A recording marks by default; pass
// Marks(false) to leave the marks out. A screenshot has none by default.
// Marks need guiro 0.3.0 or newer: an older server is ErrUnsupported.
func Marks(on bool) Option { return func(o *callOpts) { o.marks = &on } }

// FPS sets the frame rate of a recording (the server's default is 10).
func FPS(n int) Option { return func(o *callOpts) { o.fps = n } }

// MaxDuration ends a recording by itself after d; Stop then still answers
// the file, and Recording.Truncated says it ended this way.
func MaxDuration(d time.Duration) Option { return func(o *callOpts) { o.maxDuration = d } }

// Supports reports whether the server lists feature in GET /v1/health
// ("marks", "record"). A server older than guiro 0.3.0 lists none.
func (c *Client) Supports(feature string) bool {
	for _, f := range c.health.Features {
		if f == feature {
			return true
		}
	}
	return false
}

// requireFeature is the error of a call that needs a feature an older
// server lacks, found before any request is sent.
func (c *Client) requireFeature(feature, what string) error {
	if c.Supports(feature) {
		return nil
	}
	version := c.health.Version
	if version == "" {
		version = "of an unknown version"
	}
	return sdkError(CodeUnsupported,
		fmt.Sprintf("%s needs guiro >= 0.3.0; the server at %s is guiro %s and does not list %q in health.features",
			what, c.url, version, feature),
		"install guiro >= 0.3.0 (guiro.Start downloads it by itself when it starts its own server; "+
			"stop the old `guiro serve` or point GUIRO_BIN at a newer binary)", nil)
}

// Recording is a running recording, started by StartRecording. One
// recording runs per server. End it with Stop or StopBytes; Close ends it
// without keeping the video, so `defer rec.Close()` frees the server's one
// recording slot even when the test fails early.
type Recording struct {
	// ID is the server's id of the recording (r1, r2, ...).
	ID string
	// Width, Height and FPS of the video.
	Width, Height, FPS int

	// After Stop: frames written, frames dropped, the length of the video,
	// and whether MaxDuration ended it.
	Frames, Dropped int
	Duration        time.Duration
	Truncated       bool

	client  *Client
	mu      sync.Mutex
	stopped bool
	path    string
}

type recordReply struct {
	ID     string `json:"id"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	FPS    int    `json:"fps"`
}

// StartRecording records the one element matching selector, or the whole
// screen if selector is empty, to an MP4 until Stop. The first recording
// downloads Cisco's OpenH264 codec (about 1 MB) into the guiro cache.
// Options: FPS, Marks, MaxDuration, Timeout. A server older than guiro
// 0.3.0 is ErrUnsupported, with the fix in the message.
func (c *Client) StartRecording(ctx context.Context, selector string, opts ...Option) (*Recording, error) {
	body := map[string]any{}
	if selector == "" {
		body["screen"] = true
	} else {
		body["selector"] = selector
	}
	return c.startRecording(ctx, body, collect(opts))
}

// StartRecordingApp records the windows of the application named app.
func (c *Client) StartRecordingApp(ctx context.Context, app string, opts ...Option) (*Recording, error) {
	return c.startRecording(ctx, map[string]any{"app": app}, collect(opts))
}

func (c *Client) startRecording(ctx context.Context, body map[string]any, o *callOpts) (*Recording, error) {
	if err := c.requireFeature("record", "recording"); err != nil {
		return nil, err
	}
	wait := c.waitOf(o)
	body["timeout_ms"] = ms(wait)
	if o.fps > 0 {
		body["fps"] = o.fps
	}
	if o.marks != nil {
		body["marks"] = *o.marks
	}
	if o.maxDuration > 0 {
		body["max_seconds"] = o.maxDuration.Seconds()
	}
	var reply recordReply
	if err := c.call(ctx, http.MethodPost, "/v1/record/start", body, &reply, wait); err != nil {
		return nil, err
	}
	return &Recording{ID: reply.ID, Width: reply.Width, Height: reply.Height, FPS: reply.FPS, client: c}, nil
}

// StartRecording records the windows of this application.
func (a *App) StartRecording(ctx context.Context, opts ...Option) (*Recording, error) {
	return a.client.StartRecordingApp(ctx, a.Name, opts...)
}

// StartRecording records the one match of the locator.
func (l *Locator) StartRecording(ctx context.Context, opts ...Option) (*Recording, error) {
	return l.client.StartRecording(ctx, l.selector, opts...)
}

// Stop ends the recording and writes the MP4 to path on this machine,
// creating the directories; an empty path means guiro-<id>.mp4 in the
// temporary directory. It returns the path. Stop on a recording that is
// already stopped does nothing and returns the path it wrote, so it can be
// both called and deferred.
func (r *Recording) Stop(ctx context.Context, path string) (string, error) {
	r.mu.Lock()
	if r.stopped {
		p := r.path
		r.mu.Unlock()
		return p, nil
	}
	r.mu.Unlock()
	video, err := r.finish(ctx)
	if err != nil {
		return "", err
	}
	if path == "" {
		path = filepath.Join(os.TempDir(), "guiro-"+r.ID+".mp4")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", sdkError(CodeInternal, "cannot write the video: "+err.Error(), "", err)
	}
	if err := os.WriteFile(path, video, 0o644); err != nil {
		return "", sdkError(CodeInternal, "cannot write the video: "+err.Error(), "", err)
	}
	r.mu.Lock()
	r.path = path
	r.mu.Unlock()
	return path, nil
}

// StopBytes ends the recording and returns the MP4.
func (r *Recording) StopBytes(ctx context.Context) ([]byte, error) {
	return r.finish(ctx)
}

// Close ends the recording and drops the video. It is a no-op once the
// recording is stopped.
func (r *Recording) Close() error {
	r.mu.Lock()
	done := r.stopped
	r.mu.Unlock()
	if done {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), recordStopWait+10*time.Second)
	defer cancel()
	_, err := r.finish(ctx)
	return err
}

func (r *Recording) finish(ctx context.Context) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped {
		return nil, sdkError(CodeUsage, "recording "+r.ID+" is already stopped", "", nil)
	}
	var video []byte
	hdr, err := r.client.callHeader(ctx, http.MethodPost, "/v1/record/stop", map[string]any{"id": r.ID}, &video, recordStopWait)
	if err != nil {
		return nil, err
	}
	r.stopped = true
	r.Frames = headerInt(hdr, "X-Guiro-Frames")
	r.Dropped = headerInt(hdr, "X-Guiro-Dropped")
	r.Duration = time.Duration(headerInt(hdr, "X-Guiro-Duration-Ms")) * time.Millisecond
	r.Truncated = hdr.Get("X-Guiro-Truncated") == "true"
	return video, nil
}

func headerInt(h http.Header, name string) int {
	n, _ := strconv.Atoi(h.Get(name))
	return n
}
