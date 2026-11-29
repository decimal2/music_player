//go:build windows

package desktop

import (
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/binary"

	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"unicode/utf16"
)

//go:embed session.ps1
var sessionScript string

func launch(exe string, args []string) error {
	if !filepath.IsAbs(exe) || !strings.EqualFold(filepath.Base(exe), "QQMusic.exe") {
		return fmt.Errorf("请指定 QQMusic.exe 的绝对路径，收到 %q", exe)
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir = filepath.Dir(exe)
	cmd.Env = childEnv(os.Environ())
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动 QQ 音乐失败 (%s): %w", exe, err)
	}
	// On a cold start this process may become the long-lived player. Release
	// our handle without attaching its lifetime to the terminal request.
	return cmd.Process.Release()
}

// Status returns the last published timeline (which can be absent or stale).
func Status(ctx context.Context) (State, error) { return windowsHelper.query(ctx, "status") }

// Toggle waits for QQ Music to report the opposite of its original state.
func Toggle(ctx context.Context) error { _, err := windowsHelper.query(ctx, "toggle"); return err }

// -EncodedCommand uses UTF-16LE and keeps the embedded script intact on
// Windows PowerShell 5.1 regardless of the current console code page.
func encodedScript(s string) string {
	units := utf16.Encode([]rune(s))
	b := make([]byte, 2*len(units))
	for i, u := range units {
		binary.LittleEndian.PutUint16(b[i*2:], u)
	}
	return base64.StdEncoding.EncodeToString(b)
}

var windowsHelper = newHelper(func() *exec.Cmd {
	powerShell := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.Command(powerShell, "-NoLogo", "-NoProfile", "-NonInteractive", "-Mta", "-EncodedCommand", encodedScript(sessionScript))
	cmd.Env = childEnv(os.Environ())
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd
})
