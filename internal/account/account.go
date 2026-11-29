// Package account implements per-user QQ Music QR sessions. The embedded
// bridge invokes the maintained SDK in an isolated local subprocess.
package account

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"music_player/internal/qqmusic"
)

//go:embed bridge.py
var bridge string

type Choice struct {
	ID   int64
	Name string
}
type request struct {
	Op         string          `json:"op"`
	Method     string          `json:"method,omitempty"`
	Device     string          `json:"device"`
	Credential json.RawMessage `json:"credential,omitempty"`
	ID         int64           `json:"id,omitempty"`
	MID        string          `json:"mid,omitempty"`
}

func interpreter() (string, error) {
	if runtime.GOOS == "windows" {
		exe, err := os.Executable()
		if err != nil {
			return "", fmt.Errorf("定位播放器目录: %w", err)
		}
		// Resolve from the installed player even when launched from another directory.
		python := filepath.Join(filepath.Dir(exe), ".venv", "Scripts", "python.exe")
		if info, err := os.Stat(python); err == nil && info.Mode().IsRegular() {
			return python, nil
		}
	}
	if override := os.Getenv("MUSIC_PLAYER_PYTHON"); override != "" {
		return exec.LookPath(override)
	}
	var p string
	if runtime.GOOS == "windows" {
		p = filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "music_player", "venv", "Scripts", "python.exe")
	} else {
		base := os.Getenv("XDG_DATA_HOME")
		if base == "" {
			home, _ := os.UserHomeDir()
			base = filepath.Join(home, ".local", "share")
		}
		p = filepath.Join(base, "music_player", "venv", "bin", "python")
	}
	if _, err := os.Stat(p); err == nil {
		return p, nil
	}
	for _, cmd := range []string{"python3", "python"} {
		if p, err := exec.LookPath(cmd); err == nil {
			return p, nil
		}
	}
	return "", errors.New("找不到 Python 扫码组件，请先运行安装脚本")
}

func Current(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	b, err := load()
	if err != nil || b == nil {
		return "", err
	}
	return identity(b)
}

func Login(ctx context.Context) (string, error) { return LoginWith(ctx, "qq") }

// LoginWith supports qq (mobile QQ), wx (WeChat) and mobile (QQ Music app).
func LoginWith(ctx context.Context, method string) (string, error) {
	labels := map[string]string{"qq": "手机 QQ", "wx": "微信", "mobile": "手机 QQ 音乐"}
	label, ok := labels[method]
	if !ok {
		return "", errors.New("扫码类型须为 qq、wx 或 mobile")
	}
	fmt.Fprintf(os.Stderr, "正在获取二维码，请使用%s扫一扫，然后在手机上确认。Ctrl+C 可取消。\n", label)
	restore := qrConsole()
	defer restore()
	var raw json.RawMessage
	if err := invoke(ctx, request{Op: "login", Method: method}, &raw); err != nil {
		return "", err
	}
	id, err := identity(raw)
	if err != nil {
		return "", err
	}
	if err := save(raw); err != nil {
		return "", fmt.Errorf("保存扫码会话: %w", err)
	}
	return id, nil
}

type accountContextKey struct{}

// ForUser binds subsequent requests to the library displayed in this terminal.
// A second terminal can log into another account while the first remains open.
func ForUser(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, accountContextKey{}, id)
}

func Lists(ctx context.Context) ([]Choice, error) {
	var choices []Choice
	err := invoke(ctx, request{Op: "lists"}, &choices)
	return choices, err
}
func Fetch(ctx context.Context, id int64) (qqmusic.Playlist, error) {
	var p qqmusic.Playlist
	if id <= 0 {
		return p, errors.New("无效的歌单 ID")
	}
	err := invoke(ctx, request{Op: "fetch", ID: id}, &p)
	if err == nil && p.ID != id {
		return qqmusic.Playlist{}, errors.New("歌单编号不匹配")
	}
	return p, err
}
func Stream(ctx context.Context, t qqmusic.Track) (string, error) {
	var u string
	if t.MID == "" {
		return "", errors.New("曲目缺少 MID")
	}
	err := invoke(ctx, request{Op: "stream", MID: t.MID}, &u)
	return u, err
}

func invoke(ctx context.Context, r request, out any) error {
	dir, err := accountDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	r.Device = filepath.Join(dir, "device.json")
	if r.Op != "login" {
		r.Credential, err = load()
		if err != nil {
			return err
		}
		if expected, _ := ctx.Value(accountContextKey{}).(string); expected != "" {
			id, e := identity(r.Credential)
			if e != nil || id != expected {
				return fmt.Errorf("本机扫码账号已切换或退出，请重新启动播放器: %w", qqmusic.ErrAuthorization)
			}
		}
		if len(r.Credential) == 0 {
			return fmt.Errorf("请先扫码登录: %w", qqmusic.ErrAuthorization)
		}
	}
	python, err := interpreter()
	if err != nil {
		return err
	}
	input, err := json.Marshal(r)
	if err != nil {
		return err
	}
	timeout := 90 * time.Second
	if r.Op == "login" {
		timeout = 3 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, python, "-I", "-X", "utf8", "-B", "-u", "-c", bridge)
	cmd.WaitDelay = time.Second
	cmd.Stdin = bytes.NewReader(input)
	cmd.Dir = dir
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动扫码组件: %w", err)
	}
	stopReading := context.AfterFunc(ctx, func() { _ = stdout.Close() })
	defer stopReading()
	scan := bufio.NewScanner(stdout)
	scan.Buffer(make([]byte, 4096), 32<<20)
	var replyErr error
	gotValue := false
	for scan.Scan() {
		var msg struct {
			QR      []byte
			Scanned bool
			Value   json.RawMessage
			Error   string
			Expired bool
		}
		if err := json.Unmarshal(scan.Bytes(), &msg); err != nil {
			replyErr = errors.New("扫码组件返回了意外的数据")
			break
		}
		switch {
		case msg.Error != "":
			replyErr = errors.New(msg.Error)
			if msg.Expired {
				replyErr = fmt.Errorf("%s: %w", msg.Error, qqmusic.ErrAuthorization)
			}
		case r.Op == "login" && len(msg.QR) > 0:
			replyErr = drawQR(os.Stderr, msg.QR)
		case r.Op == "login" && msg.Scanned:
			fmt.Fprintln(os.Stderr, "已扫码，等待手机确认…")
		case msg.Value != nil:
			gotValue = true
			replyErr = json.Unmarshal(msg.Value, out)
		default:
			replyErr = errors.New("账号组件返回了未知消息")
		}
		if replyErr != nil {
			break
		}
	}
	if scan.Err() != nil {
		replyErr = scan.Err()
	}
	if replyErr != nil {
		_ = cmd.Process.Kill()
	}
	err = cmd.Wait()
	if ctx.Err() != nil {
		return fmt.Errorf("QQ 音乐操作取消或超时: %w", ctx.Err())
	}
	if replyErr != nil {
		return replyErr
	}
	if err != nil || !gotValue {
		return errors.New("扫码组件运行失败，请重新运行安装脚本并确认 Python 版本 ≥3.10")
	}
	return nil
}
