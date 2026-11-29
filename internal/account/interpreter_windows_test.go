package account

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestInstalledInterpreterFromAnotherDirectory(t *testing.T) {
	if want := os.Getenv("MUSIC_PLAYER_TEST_EXPECT_PYTHON"); want != "" {
		got, err := interpreter()
		if err != nil || got != want {
			t.Fatalf("interpreter() = %q, %v; want %q", got, err, want)
		}
		return
	}

	root := t.TempDir()
	player := filepath.Join(root, "music_player.exe")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(player, binary, 0700); err != nil {
		t.Fatal(err)
	}
	python := filepath.Join(root, ".venv", "Scripts", "python.exe")
	if err := os.MkdirAll(filepath.Dir(python), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(python, nil, 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(player, "-test.run=^TestInstalledInterpreterFromAnotherDirectory$")
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), "MUSIC_PLAYER_TEST_EXPECT_PYTHON="+python,
		"MUSIC_PLAYER_PYTHON="+filepath.Join(root, "previous-install", "python.exe"))
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("run from another directory: %v\n%s", err, output)
	}
}
