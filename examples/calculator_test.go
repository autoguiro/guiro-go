package examples

import (
	"os/exec"
	"testing"

	"github.com/autoguiro/guiro-go"
	"github.com/autoguiro/guiro-go/guirotest"
)

// TestStandCalculator is the accessibility scenario of guiro's
// docs/testing.md, the same in every SDK: 17 × 23 in gnome-calculator, then
// a wait for 391 on the display. It runs in a graphical session where
// gnome-calculator is installed; like TestStandKeslGUI it uses the server on
// the usual port when one is running, and otherwise starts one.
func TestStandCalculator(t *testing.T) {
	if _, err := exec.LookPath("gnome-calculator"); err != nil {
		t.Skip("gnome-calculator is not installed")
	}
	c := guirotest.Start(t, guiro.Options{})
	app := guirotest.Launch(t, c, "gnome-calculator")
	for _, key := range []string{"1", "7", "×", "2", "3", "="} {
		if _, err := app.Locator(`button[name="` + key + `"]`).Invoke(ctx(t)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := app.Locator(`edit[value~="391"]`).Wait(ctx(t)); err != nil {
		t.Fatal(err)
	}
}
