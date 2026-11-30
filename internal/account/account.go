// Package account implements per-user QQ Music QR sessions. The embedded
// bridge invokes the maintained SDK in an isolated local subprocess.
package account

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"music_player/internal/qqmusic"
)

//go:embed bridge.py
var bridge string

type Choice struct {
	ID   int64
	Name string
}
type request struct {
	Op         string              `json:"op"`
	Method     string              `json:"method,omitempty"`
	Device     string              `json:"device"`
	Credential json.RawMessage     `json:"credential,omitempty"`
	ID         int64               `json:"id,omitempty"`
	MID        string              `json:"mid,omitempty"`
	MediaMID   string              `json:"media_mid,omitempty"`
	SongType   int                 `json:"song_type,omitempty"`
	Preview    bool                `json:"preview,omitempty"`
	Kind       qqmusic.CatalogKind `json:"kind,omitempty"`
	Query      string              `json:"query,omitempty"`
	CatalogID  string              `json:"catalog_id,omitempty"`
	Page       int                 `json:"page,omitempty"`
}

func interpreter() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("定位播放器目录: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	root := filepath.Dir(exe)
	candidates := []string{filepath.Join(root, "python-runtime", "bin", "python3"), filepath.Join(root, ".venv", "bin", "python")}
	if runtime.GOOS == "windows" {
		candidates = []string{filepath.Join(root, "python-runtime", "python.exe"), filepath.Join(root, ".venv", "Scripts", "python.exe")}
	}
	for _, python := range candidates {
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

// PrepareLogin reports complete UI frames and returns a one-shot commit for
// the event loop. A late QR result from a dismissed dialog cannot change users.
func PrepareLogin(ctx context.Context, method string, display func(string)) (func() (string, error), error) {
	labels := map[string]string{"qq": "手机 QQ", "wx": "微信", "mobile": "手机 QQ 音乐"}
	label, ok := labels[method]
	if !ok {
		return nil, errors.New("扫码类型须为 qq、wx 或 mobile")
	}
	instruction := fmt.Sprintf("请使用%s扫一扫，然后在手机上确认。", label)
	display("正在获取二维码…" + instruction)
	var raw json.RawMessage
	events := func(qr []byte) error {
		if qr == nil {
			display("已扫码，等待手机确认…")
			return nil
		}
		var frame strings.Builder
		frame.WriteString(instruction + "\n")
		if err := drawQR(&frame, qr); err != nil {
			return err
		}
		display(strings.TrimSuffix(frame.String(), "\n"))
		return nil
	}
	if err := invokeEvents(ctx, request{Op: "login", Method: method}, &raw, bridgeEvents{qr: events}); err != nil {
		return nil, err
	}
	id, err := identity(raw)
	if err != nil {
		return nil, err
	}
	return func() (string, error) {
		if err := save(raw); err != nil {
			return "", fmt.Errorf("保存扫码会话: %w", err)
		}
		return id, nil
	}, nil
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

func SearchCatalog(ctx context.Context, kind qqmusic.CatalogKind, query string, page int) (qqmusic.CatalogPage, error) {
	query = strings.TrimSpace(query)
	if query == "" || utf8.RuneCountInString(query) > 200 || page < 1 || page > 10000 {
		return qqmusic.CatalogPage{}, errors.New("请输入有效的关键词和搜索页码")
	}
	out := qqmusic.CatalogPage{Kind: kind, Name: "搜索 · " + query}
	switch kind {
	case qqmusic.CatalogSongs:
		list, more, err := qqmusic.SearchPage(ctx, query, page)
		out.Tracks, out.More = list.Tracks, more
		return out, err
	case qqmusic.CatalogPlaylists, qqmusic.CatalogAlbums, qqmusic.CatalogUsers:
		err := invoke(ctx, request{Op: "catalog_search", Kind: kind, Query: query, Page: page}, &out)
		return out, err
	default:
		return qqmusic.CatalogPage{}, errors.New("未知的搜索分类")
	}
}

func OpenCatalog(ctx context.Context, item qqmusic.CatalogEntry, page int) (qqmusic.CatalogPage, error) {
	out := qqmusic.CatalogPage{Name: item.Name, Kind: qqmusic.CatalogSongs}
	if strings.TrimSpace(item.ID) == "" || len(item.ID) > 256 || page < 1 || page > 10000 {
		return out, errors.New("无效的曲库编号或页码")
	}
	switch item.Kind {
	case qqmusic.CatalogUsers:
		out.Kind = qqmusic.CatalogPlaylists
	case qqmusic.CatalogAlbums, qqmusic.CatalogPlaylists, qqmusic.CatalogArtists:
	default:
		return out, errors.New("无法打开这种曲库条目")
	}
	err := invoke(ctx, request{Op: "catalog_open", Kind: item.Kind, CatalogID: item.ID, Page: page}, &out)
	return out, err
}

func Fetch(ctx context.Context, id int64) (qqmusic.Playlist, error) {
	return FetchPages(ctx, id, nil)
}
func FetchPages(ctx context.Context, id int64, preview qqmusic.Preview) (qqmusic.Playlist, error) {
	var p qqmusic.Playlist
	if id <= 0 {
		return p, errors.New("无效的歌单 ID")
	}
	var prefix qqmusic.Playlist
	var total int
	events := bridgeEvents{}
	if preview != nil {
		events.page = func(page qqmusic.Playlist, n int) error {
			if page.ID != id || page.Name == "" || len(page.Tracks) == 0 || len(prefix.Tracks)+len(page.Tracks) >= n || prefix.ID != 0 && (total != n || prefix.Name != page.Name) {
				return errors.New("歌单预览页信息不一致")
			}
			prefix.ID, prefix.Name, total = id, page.Name, n
			prefix.Tracks = append(prefix.Tracks, page.Tracks...)
			preview(prefix, total)
			return nil
		}
	}
	err := invokeEvents(ctx, request{Op: "fetch", ID: id, Preview: preview != nil}, &p, events)
	if err == nil && p.ID != id {
		return qqmusic.Playlist{}, errors.New("歌单编号不匹配")
	}
	return p, err
}

// Scope a short-lived, in-memory stream address to the credential that requested it.
// Re-reading the protected session also detects logout in another running terminal.
func StreamSession(ctx context.Context) ([32]byte, error) {
	raw, err := boundCredential(ctx)
	return sha256.Sum256(raw), err
}

func boundCredential(ctx context.Context) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	raw, err := load()
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("请先扫码登录: %w", qqmusic.ErrAuthorization)
	}
	if expected, _ := ctx.Value(accountContextKey{}).(string); expected != "" {
		id, err := identity(raw)
		if err != nil || id != expected {
			return nil, fmt.Errorf("本机扫码账号已切换，请重新登录: %w", qqmusic.ErrAuthorization)
		}
	}
	return raw, nil
}

func invoke(ctx context.Context, r request, out any) error {
	return invokeEvents(ctx, r, out, bridgeEvents{})
}

type bridgeEvents struct {
	qr   func([]byte) error
	page func(qqmusic.Playlist, int) error
}

func invokeEvents(ctx context.Context, r request, out any, events bridgeEvents) error {
	dir, err := accountDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	r.Device = filepath.Join(dir, "device.json")
	if r.Op != "login" {
		r.Credential, err = boundCredential(ctx)
		if err != nil {
			return err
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
			Page    *qqmusic.Playlist
			Total   int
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
		case events.qr != nil && len(msg.QR) > 0:
			replyErr = events.qr(msg.QR)
		case events.qr != nil && msg.Scanned:
			replyErr = events.qr(nil)
		case events.page != nil && msg.Page != nil:
			replyErr = events.page(*msg.Page, msg.Total)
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
