package account

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestLocalAccountLifecycle(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", base)
	t.Setenv("AppData", base)
	t.Setenv("MUSIC_PLAYER_PYTHON", filepath.Join(base, "unknown"))
	id, err := Current(context.Background())
	if err != nil || id != "" {
		t.Fatalf("fresh session: %q, %v", id, err)
	}
	if err = save([]byte(`{"musicid":123,"musickey":"test"}`)); err != nil {
		t.Fatal(err)
	}
	if err = save([]byte(`{"musicid":456}`)); err == nil {
		t.Fatal("invalid login overwrote session")
	}
	id, err = Current(context.Background())
	if err != nil || id != "123" {
		t.Fatalf("saved session: %q, %v", id, err)
	}
	dir, _ := accountDir()
	info, err := os.Stat(filepath.Join(dir, "session"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatal(info.Mode())
	}
	if err = Logout(); err != nil {
		t.Fatal(err)
	}
	if err = Logout(); err != nil {
		t.Fatal(err)
	}
}

func TestQRModuleSampling(t *testing.T) {
	// Construct corner finder patterns and one asymmetric marker. Validate
	// 2:1 terminal cells, four modules of quiet zone, and the sample grid.
	const n, pitch = 33, 3
	im := image.NewGray(image.Rect(0, 0, (n+4)*pitch, (n+4)*pitch))
	for i := range im.Pix {
		im.Pix[i] = 255
	}
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			if (y == 0 || y == 6) && (x < 7 || x >= n-7) || (x == 0 || x == 6) && y < 7 || y == n-1 && x < 7 || y == 12 && x == 10 {
				for yy := 0; yy < pitch; yy++ {
					for xx := 0; xx < pitch; xx++ {
						im.SetGray((x+2)*pitch+xx, (y+2)*pitch+yy, color.Gray{Y: 0})
					}
				}
			}
		}
	}
	var data, out bytes.Buffer
	if err := png.Encode(&data, im); err != nil {
		t.Fatal(err)
	}
	if err := drawQR(&out, data.Bytes()); err != nil {
		t.Fatal(err)
	}
	rows := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(rows) != (n+9)/2 {
		t.Fatal(len(rows))
	}
	for i, line := range rows {
		cells := []rune(strings.TrimSuffix(strings.TrimPrefix(line, "\x1b[30;107m"), "\x1b[0m"))
		if len(cells) != 41 {
			t.Fatal(len(cells))
		}
		if i == 8 && cells[14] != '▀' {
			t.Fatal("marker sampled at incorrect location")
		}
	}
	if drawQR(&out, []byte("bad response")) == nil {
		t.Fatal("invalid image accepted")
	}
}

func TestChangingAccountsRequiresReopeningLibrary(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", base)
	t.Setenv("AppData", base)
	if err := save([]byte(`{"musicid":456,"musickey":"test"}`)); err != nil {
		t.Fatal(err)
	}
	ctx := ForUser(context.Background(), "123")
	if _, err := Fetch(ctx, 42); err == nil || !strings.Contains(err.Error(), "已切换") {
		t.Fatalf("expected to stop before fetching for another account: %v", err)
	}
}
