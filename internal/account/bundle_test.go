package account

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func requireInterpreter(t *testing.T, want string) string {
	t.Helper()
	got, err := interpreter()
	if err != nil {
		t.Fatal(err)
	}
	found, err := os.Stat(got)
	if err != nil {
		t.Fatal(err)
	}
	expected, err := os.Stat(want)
	if err != nil {
		t.Fatal(err)
	}
	// Windows can return either the long path or its 8.3 alias.
	if !os.SameFile(found, expected) {
		t.Fatalf("interpreter() = %q, want file %q", got, want)
	}
	return got
}

// CI places this test executable beside the extracted player and invokes it
// from another directory. Test the same interpreter lookup and private bridge
// protocol that the player's first launch uses, without making network requests.
func TestExtractedAccountRuntime(t *testing.T) {
	if os.Getenv("MUSIC_PLAYER_REQUIRE_BUNDLE") != "1" {
		t.Skip("requires extracted release")
	}
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("AppData", dir)
	t.Setenv("MUSIC_PLAYER_PYTHON", filepath.Join(dir, "absent-python"))
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(filepath.Dir(exe), "python-runtime")
	want := filepath.Join(root, "bin", "python3")
	if runtime.GOOS == "windows" {
		want = filepath.Join(root, "python.exe")
	}
	got := requireInterpreter(t, want)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	// Real bundled SDK takes the private bridge's guarded offline error path.
	cmd := exec.CommandContext(ctx, got, "-I", "-B", "-u", "-c", bridge)
	cmd.Stdin = strings.NewReader(`{"device":"device.json","op":"check","credential":{"musicid":42,"musickey":"fixture"}}`)
	cmd.Dir = dir
	out, err := cmd.Output()
	var msg struct{ Error string }
	if err != nil || json.Unmarshal(out, &msg) != nil || msg.Error != "未知的账号操作" {
		t.Fatalf("bundled SDK bridge: %v, %v", msg, err)
	}
}
