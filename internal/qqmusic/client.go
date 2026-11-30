// Package qqmusic reads QQ Music playlist and song metadata.
package qqmusic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type Artist struct {
	Name string
	MID  string `json:",omitempty"`
}

type Track struct {
	ID                 int64
	MID, Title, Artist string
	Artists            []Artist `json:",omitempty"`
	MediaMID           string   `json:",omitempty"`
	SongType           int      `json:",omitempty"`
}

// Performers returns the credits in display order. Older snapshots and the
// singerName-only endpoint have just the joined display name.
func (t Track) Performers() []Artist {
	if len(t.Artists) > 0 {
		return t.Artists
	}
	var artists []Artist
	for _, name := range strings.Split(t.Artist, " / ") {
		if name = strings.TrimSpace(name); name != "" {
			artists = append(artists, Artist{Name: name})
		}
	}
	return artists
}

// Keep the display text used by the transport and the provider identities in sync.
func (t *Track) setArtists(artists []Artist) {
	t.Artists = nil
	var names []string
	for _, a := range artists {
		a.Name = strings.TrimSpace(a.Name)
		if a.Name != "" {
			a.MID = strings.TrimSpace(a.MID)
			t.Artists = append(t.Artists, a)
			names = append(names, a.Name)
		}
	}
	t.Artist = strings.Join(names, " / ")
}

// Preview receives the validated prefix. Only the completed result is persisted.
type Preview = func(Playlist, int)

type Playlist struct {
	ID     int64
	Name   string
	Tracks []Track
}

const (
	playlistAPI  = "https://a.y.qq.com/playlists/detail"
	catalogAPI   = "https://u.y.qq.com/cgi-bin/musicu.fcg"
	skillVersion = "0.0.3"
	maxResponse  = 8 << 20
)

var ErrAuthorization = errors.New("QQ 音乐授权失败，请检查 API Key 和歌单权限")

var apiClient = &http.Client{
	Timeout:       15 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func readJSON(client *http.Client, req *http.Request, out any) error {
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return fmt.Errorf("HTTP %d: %w", resp.StatusCode, ErrAuthorization)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("QQ 音乐返回 HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return err
	}
	if len(body) > maxResponse {
		return errors.New("QQ 音乐返回的数据超出单页大小限制")
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("无法解析 QQ 音乐响应: %w", err)
	}
	return nil
}

// Fetch returns a complete, ordered snapshot or an error. A partial response
// must never overwrite a playlist already stored on disk.
func Fetch(ctx context.Context, key string, id int64) (Playlist, error) {
	return fetch(ctx, apiClient, key, id)
}

func fetch(ctx context.Context, client *http.Client, key string, id int64) (Playlist, error) {
	return fetchPages(ctx, client, key, id, nil)
}

func FetchPages(ctx context.Context, key string, id int64, preview Preview) (Playlist, error) {
	return fetchPages(ctx, apiClient, key, id, preview)
}
func fetchPages(ctx context.Context, client *http.Client, key string, id int64, preview Preview) (Playlist, error) {
	key = strings.TrimSpace(key)
	if id <= 0 {
		return Playlist{}, errors.New("歌单 ID 必须是正整数")
	}
	if key == "" {
		return fetchPublic(ctx, client, id, preview)
	}
	p := Playlist{ID: id}
	var expected *int
	for page := 0; page < 1000; page++ {
		body, err := json.Marshal(map[string]any{
			"params": map[string]any{"dissId": id, "page": page},
			"comm":   map[string]string{"skill_version": skillVersion},
		})
		if err != nil {
			return Playlist{}, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, playlistAPI, bytes.NewReader(body))
		if err != nil {
			return Playlist{}, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+key)
		var data struct {
			Ret    int    `json:"ret"`
			SubRet int    `json:"sub_ret"`
			Msg    string `json:"msg"`
			ID     int64  `json:"dissId"`
			Name   string `json:"dissName"`
			Total  *int   `json:"totalNum"`
			More   bool   `json:"hasMore"`
			Tracks []struct {
				MID    string `json:"songMid"`
				Title  string `json:"songName"`
				Artist string `json:"singerName"`
			} `json:"trackList"`
		}
		if err := readJSON(client, req, &data); err != nil {
			return Playlist{}, fmt.Errorf("读取歌单第 %d 页: %w", page+1, err)
		}
		if data.Ret == 11534343 || strings.EqualFold(strings.TrimSpace(data.Msg), "unauthorized") {
			return Playlist{}, ErrAuthorization
		}
		if data.Ret != 0 || data.SubRet != 0 {
			return Playlist{}, fmt.Errorf("QQ 音乐接口返回 %d/%d：%s", data.Ret, data.SubRet, strings.ReplaceAll(data.Msg, key, "***"))
		}
		if data.ID != id || (page == 0 && strings.TrimSpace(data.Name) == "") {
			return Playlist{}, errors.New("未获得对应歌单，检查歌单 ID 和访问权限")
		}
		if page == 0 {
			p.Name = data.Name
		}
		if data.Total != nil {
			if *data.Total < 0 || (expected != nil && *expected != *data.Total) {
				return Playlist{}, errors.New("读取期间歌单曲目数发生变化，请刷新重试")
			}
			expected = data.Total
		}
		for _, t := range data.Tracks {
			if strings.TrimSpace(t.MID) == "" || strings.TrimSpace(t.Title) == "" {
				return Playlist{}, errors.New("歌单中含有缺少标识或标题的曲目，未更新列表")
			}
			p.Tracks = append(p.Tracks, Track{MID: t.MID, Title: t.Title, Artist: t.Artist})
		}
		if !data.More {
			if expected != nil && len(p.Tracks) != *expected {
				return Playlist{}, fmt.Errorf("歌单应有 %d 首，实际收到 %d 首，请刷新重试", *expected, len(p.Tracks))
			}
			return p, nil
		}
		if len(data.Tracks) == 0 || (expected != nil && len(p.Tracks) >= *expected) {
			return Playlist{}, errors.New("歌单分页响应不一致，请刷新重试")
		}
		if preview != nil && expected != nil {
			preview(p, *expected)
		}
	}
	return Playlist{}, errors.New("歌单超出分页限制")
}
