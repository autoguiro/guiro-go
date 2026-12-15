package guirotest

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/autoguiro/guiro-go"
)

func fixture(t *testing.T) string {
	d := os.Getenv("GUIRO_CONFORMANCE")
	if d == "" {
		t.Skip("GUIRO_CONFORMANCE is not set")
	}
	p, err := filepath.Abs(filepath.Join(d, "fixtures", "sample-app.json"))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestStartAndArtifacts(t *testing.T) {
	var url string
	t.Run("server per test", func(t *testing.T) {
		c := Start(t, guiro.Options{Port: guiro.FreePort, Fixture: fixture(t)})
		if !c.OwnsServer() {
			t.Fatal("FreePort must start an own server")
		}
		url = c.URL()

		t.Setenv("GUIRO_ARTIFACTS_DIR", t.TempDir())
		dir := SaveArtifacts(t, c, "sample-app")
		png, err := os.ReadFile(filepath.Join(dir, artifactStem(t)+".png"))
		if err != nil || !bytes.HasPrefix(png, []byte("\x89PNG")) {
			t.Fatalf("<test>.png: %v", err)
		}
		tree, err := os.ReadFile(filepath.Join(dir, artifactStem(t)+".tree.txt"))
		if err != nil || !strings.Contains(string(tree), `button "Scan"`) {
			t.Fatalf("<test>.tree.txt: %q, %v", tree, err)
		}
		if !strings.HasPrefix(filepath.Base(dir), "TestStartAndArtifacts_server_per_test-") {
			t.Errorf("artifact dir %s is not named after the test", dir)
		}
	})
	if url == "" {
		return
	}
	if guiro.IsRunning(context.Background(), url) {
		t.Fatal("t.Cleanup did not stop the server of the subtest")
	}
}

func TestOptionsFromFlags(t *testing.T) {
	*flagBin = "/opt/guiro"
	*flagPort = 7400
	defer func() { *flagBin, *flagPort = "", 0 }()
	o := merge([]guiro.Options{{Fixture: "f.json"}})
	if o.Binary != "/opt/guiro" || o.Port != 7400 || o.Fixture != "f.json" {
		t.Fatalf("merge: %+v", o)
	}
}

// fakeT stands in for a test that fails: Watch looks only at Failed, Name,
// Logf and Cleanup, and the cleanups run when the fake test "ends".
type fakeT struct {
	testing.TB
	name     string
	failed   bool
	logs     []string
	cleanups []func()
}

func (f *fakeT) Name() string                 { return f.name }
func (f *fakeT) Failed() bool                 { return f.failed }
func (f *fakeT) Cleanup(fn func())            { f.cleanups = append(f.cleanups, fn) }
func (f *fakeT) Logf(format string, a ...any) { f.logs = append(f.logs, fmt.Sprintf(format, a...)) }
func (f *fakeT) end() {
	for i := len(f.cleanups) - 1; i >= 0; i-- {
		f.cleanups[i]()
	}
}

func needRecording(t *testing.T, c *guiro.Client) {
	t.Helper()
	if !c.Supports("record") {
		t.Skipf("guiro %s lists no `record` in health.features", c.ServerInfo().Version)
	}
}

func videoRun(t *testing.T, c *guiro.Client, mode string, failed bool) (files []string, logs []string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("GUIRO_ARTIFACTS_DIR", dir)
	t.Setenv("GUIRO_VIDEO", mode)
	ft := &fakeT{TB: t, name: "TestScan/video"}
	Watch(ft, c, "sample-app")
	ft.failed = failed
	ft.end()
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files = append(files, d.Name())
		}
		return nil
	})
	return files, ft.logs
}

func TestVideoModes(t *testing.T) {
	c := Start(t, guiro.Options{Port: guiro.FreePort, Fixture: fixture(t)})
	needRecording(t, c)
	want := func(got []string, names ...string) {
		t.Helper()
		sort.Strings(got)
		if strings.Join(got, ",") != strings.Join(names, ",") {
			t.Errorf("files %v, want %v", got, names)
		}
	}
	t.Run("off leaves nothing for a passing test", func(t *testing.T) {
		files, _ := videoRun(t, c, "", false)
		want(files)
	})
	t.Run("retain-on-failure: a passing test leaves nothing", func(t *testing.T) {
		files, _ := videoRun(t, c, "retain-on-failure", false)
		want(files)
		// and the server's recording slot is free again
		rec, err := c.StartRecordingApp(context.Background(), "sample-app")
		if err != nil {
			t.Fatalf("the recording of the passing test was not ended: %v", err)
		}
		_ = rec.Close()
	})
	t.Run("retain-on-failure: a failed test leaves video, screenshot and tree", func(t *testing.T) {
		files, logs := videoRun(t, c, "retain-on-failure", true)
		want(files, "TestScan_video.mp4", "TestScan_video.png", "TestScan_video.tree.txt")
		if !strings.Contains(strings.Join(logs, "\n"), "video saved in") {
			t.Errorf("the log does not name the video: %v", logs)
		}
	})
	t.Run("on: a passing test keeps the video", func(t *testing.T) {
		files, _ := videoRun(t, c, "on", false)
		want(files, "TestScan_video.mp4")
	})
}

func TestVideoModeSetting(t *testing.T) {
	for env, want := range map[string]string{"": VideoOff, "off": VideoOff, "ON": VideoOn, " retain-on-failure ": VideoRetainOnFailure, "sometimes": VideoOff} {
		t.Setenv("GUIRO_VIDEO", env)
		if got := VideoMode(); got != want {
			t.Errorf("GUIRO_VIDEO=%q: %q, want %q", env, got, want)
		}
	}
}
