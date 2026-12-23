package browser

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The script is read when it is run, so nothing else would notice a mistake.
func TestScriptCompiles(t *testing.T) {
	if _, err := exec.LookPath("osacompile"); err != nil {
		t.Skip("AppleScript is only on macOS")
	}
	cmd := exec.Command("osacompile", "-o", filepath.Join(t.TempDir(), "show.scpt"), "-")
	cmd.Stdin = strings.NewReader(show)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("%v: %s", err, out)
	}
}
