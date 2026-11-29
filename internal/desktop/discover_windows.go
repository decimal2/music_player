//go:build windows

package desktop

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Locate prefers an already running copy, including installations on custom
// drives. Query App Paths for closed clients registered with the Windows shell.
func Locate(ctx context.Context) string {
	if exe, err := exec.LookPath("QQMusic.exe"); err == nil && filepath.IsAbs(exe) {
		return exe
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	const script = `[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false)
$p = Get-Process -Name QQMusic -ErrorAction SilentlyContinue | Select-Object -First 1 -ExpandProperty Path
if (!$p) {
    foreach ($k in @('HKCU:\Software','HKLM:\SOFTWARE','HKLM:\SOFTWARE\WOW6432Node')) {
        $entry = Get-Item "$k\Microsoft\Windows\CurrentVersion\App Paths\QQMusic.exe" -ErrorAction SilentlyContinue
        if ($entry) { $p = $entry.GetValue(''); if ($p) {break} }
    }
}
if ($p) {[Console]::WriteLine($p)}`
	ps := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.CommandContext(ctx, ps, "-NoProfile", "-NonInteractive", "-EncodedCommand", encodedScript(script))
	cmd.Env = childEnv(os.Environ())
	if output, err := cmd.Output(); err == nil {
		candidate := strings.Trim(strings.TrimSpace(string(output)), `"`)
		if filepath.IsAbs(candidate) && strings.EqualFold(filepath.Base(candidate), "QQMusic.exe") {
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				return candidate
			}
		}
	}
	for _, root := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles"), os.Getenv("LOCALAPPDATA")} {
		if root == "" {
			continue
		}
		for _, dir := range []string{filepath.Join(root, "Tencent", "QQMusic"), filepath.Join(root, "Tencent Music", "QQMusic")} {
			if exe := filepath.Join(dir, "QQMusic.exe"); fileExists(exe) {
				return exe
			}
			matches, _ := filepath.Glob(filepath.Join(dir, "QQMusic*", "QQMusic.exe"))
			for i := len(matches) - 1; i >= 0; i-- {
				if fileExists(matches[i]) {
					return matches[i]
				}
			}
		}
	}
	return ""
}
func fileExists(p string) bool { info, err := os.Stat(p); return err == nil && !info.IsDir() }
