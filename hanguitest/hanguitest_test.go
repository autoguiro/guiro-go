package hanguitest

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/insigmo/hangui-go"
)

func fixture(t *testing.T) string {
	d := os.Getenv("HANGUI_CONFORMANCE")
	if d == "" {
		t.Skip("HANGUI_CONFORMANCE is not set")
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
		c := Start(t, hangui.Options{Port: hangui.FreePort, Fixture: fixture(t)})
		if !c.OwnsServer() {
			t.Fatal("FreePort must start an own server")
		}
		url = c.URL()

		t.Setenv("HANGUI_ARTIFACTS_DIR", t.TempDir())
		dir := SaveArtifacts(t, c, "sample-app")
		png, err := os.ReadFile(filepath.Join(dir, "screenshot.png"))
		if err != nil || !bytes.HasPrefix(png, []byte("\x89PNG")) {
			t.Fatalf("screenshot.png: %v", err)
		}
		tree, err := os.ReadFile(filepath.Join(dir, "tree.txt"))
		if err != nil || !strings.Contains(string(tree), `button "Scan"`) {
			t.Fatalf("tree.txt: %q, %v", tree, err)
		}
		if !strings.HasPrefix(filepath.Base(dir), "TestStartAndArtifacts_server_per_test-") {
			t.Errorf("artifact dir %s is not named after the test", dir)
		}
	})
	if url == "" {
		return
	}
	if hangui.IsRunning(context.Background(), url) {
		t.Fatal("t.Cleanup did not stop the server of the subtest")
	}
}

func TestOptionsFromFlags(t *testing.T) {
	*flagBin = "/opt/hangui"
	*flagPort = 7400
	defer func() { *flagBin, *flagPort = "", 0 }()
	o := merge([]hangui.Options{{Fixture: "f.json"}})
	if o.Binary != "/opt/hangui" || o.Port != 7400 || o.Fixture != "f.json" {
		t.Fatalf("merge: %+v", o)
	}
}
