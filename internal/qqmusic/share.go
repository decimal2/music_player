package qqmusic

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	shareURL      = regexp.MustCompile("https?://[^[:space:]<>\x22《》【】（）。，]+")
	playlistPath  = regexp.MustCompile(`(?i)/(?:playlist|taoge)/([0-9]+)(?:\.html)?/?$`)
	errPlaylistID = errors.New("请输入 QQ 音乐的数字歌单 ID 或歌单分享链接")
)

func positiveID(s string) (int64, error) {
	if s == "" || strings.Trim(s, "0123456789") != "" {
		return 0, errPlaylistID
	}
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil || id < 1 {
		return 0, errPlaylistID
	}
	return id, nil
}

func allowedShareURL(u *url.URL) bool {
	host := strings.ToLower(u.Hostname())
	return u.User == nil && u.Port() == "" && (u.Scheme == "https" || u.Scheme == "http") &&
		(host == "y.qq.com" || strings.HasSuffix(host, ".y.qq.com"))
}

func parseShare(input string) (*url.URL, error) {
	raw := shareURL.FindString(input)
	u, err := url.Parse(raw)
	if err != nil || !allowedShareURL(u) {
		return nil, errPlaylistID
	}
	return u, nil
}

func idFromURL(u *url.URL) (int64, error) {
	if m := playlistPath.FindStringSubmatch(u.Path); m != nil {
		return positiveID(m[1])
	}
	q := u.Query()
	for _, k := range []string{"disstid", "dissid", "playlistid"} {
		if v := q.Get(k); v != "" {
			return positiveID(v)
		}
	}
	p := strings.ToLower(u.Path)
	if strings.HasSuffix(p, "/taoge.html") || strings.HasSuffix(p, "/playlist.html") {
		return positiveID(q.Get("id"))
	}
	return 0, errPlaylistID
}

// ParsePlaylistID parses numeric IDs and expanded QQ Music playlist URLs offline.
func ParsePlaylistID(input string) (int64, error) {
	input = strings.TrimSpace(input)
	if id, err := positiveID(input); err == nil {
		return id, nil
	}
	u, err := parseShare(input)
	if err != nil {
		return 0, err
	}
	return idFromURL(u)
}

// ResolvePlaylistInput additionally follows QQ Music's own shortened share URLs.
// Short links are resolved separately from authenticated API requests.
func ResolvePlaylistInput(ctx context.Context, input string) (int64, error) {
	return resolvePlaylistInput(ctx, input, nil)
}
func resolvePlaylistInput(ctx context.Context, input string, transport http.RoundTripper) (int64, error) {
	if id, err := ParsePlaylistID(input); err == nil {
		return id, nil
	}
	u, err := parseShare(input)
	if err != nil || u.Path != "/base/fcgi-bin/u" {
		return 0, errPlaylistID
	}
	u.Scheme = "https"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return 0, err
	}
	client := http.Client{Timeout: 12 * time.Second, Transport: transport, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 6 || !allowedShareURL(req.URL) {
			return errors.New("QQ 音乐分享链接跳转异常")
		}
		if _, err := idFromURL(req.URL); err == nil {
			return http.ErrUseLastResponse
		}
		if req.URL.Scheme != "https" {
			return errors.New("分享链接未通过 HTTPS 跳转")
		}
		return nil
	}}
	resp, err := client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("展开歌单短链接失败，请粘贴完整地址或数字 ID: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		dest, err := resp.Location()
		if err == nil && allowedShareURL(dest) {
			return idFromURL(dest)
		}
	}
	return 0, errors.New("短链接未跳转到歌单，请用浏览器打开并复制完整歌单地址或数字 ID")
}
