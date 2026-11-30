package qqmusic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// Public playlists can be read from the same catalog the QQ Music web client
// uses. The gateway for account-authorized playlists is handled by Fetch.
func fetchPublic(ctx context.Context, client *http.Client, id int64, preview Preview) (Playlist, error) {
	const pageSize = 100
	p := Playlist{ID: id}
	var expected int
	for page := 0; page < 1000; page++ {
		offset := len(p.Tracks)
		params := map[string]any{"disstid": id, "song_begin": offset, "song_num": pageSize, "onlysonglist": 0, "orderlist": 1, "tag": 1, "userinfo": 1}
		payload, err := json.Marshal(map[string]any{"comm": map[string]int{"ct": 24, "cv": 0}, "list": map[string]any{"module": "music.srfDissInfo.aiDissInfo", "method": "uniform_get_Dissinfo", "param": params}})
		if err != nil {
			return Playlist{}, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, catalogAPI+"?"+url.Values{"data": {string(payload)}}.Encode(), nil)
		if err != nil {
			return Playlist{}, err
		}
		req.Header.Set("Referer", "https://y.qq.com/")
		var r struct {
			Code *int `json:"code"`
			List struct {
				Code *int `json:"code"`
				Data struct {
					Code    *int `json:"code"`
					Subcode int  `json:"subcode"`
					Total   *int `json:"total_song_num"`
					More    *int `json:"hasmore"`
					Dir     struct {
						ID    int64
						Title string
					} `json:"dirinfo"`
					Songs []struct {
						ID               int64
						MID, Title, Name string
						File             struct {
							MediaMID string `json:"media_mid"`
						}
						Type   *int
						Singer []Artist
					} `json:"songlist"`
				} `json:"data"`
			} `json:"list"`
		}
		if err := readJSON(client, req, &r); err != nil {
			return Playlist{}, fmt.Errorf("读取公开歌单第 %d 页: %w", page+1, err)
		}
		d := r.List.Data
		if r.Code == nil || *r.Code != 0 || r.List.Code == nil || *r.List.Code != 0 || d.Code == nil || *d.Code != 0 || d.Subcode != 0 || d.Dir.ID != id {
			return Playlist{}, errors.New("QQ 音乐暂未提供这个公开歌单，请检查分享链接或使用有访问权限的 QQ 音乐 API Key")
		}
		if d.Total == nil || *d.Total < 0 || d.More == nil || (*d.More != 0 && *d.More != 1) {
			return Playlist{}, errors.New("公开歌单分页信息不完整")
		}
		if page == 0 {
			expected = *d.Total
			p.Name = d.Dir.Title
			if strings.TrimSpace(p.Name) == "" {
				return Playlist{}, errors.New("公开歌单缺少名称")
			}
		}
		if *d.Total != expected {
			return Playlist{}, errors.New("读取期间歌单曲目数发生变化，请刷新重试")
		}
		for _, s := range d.Songs {
			title := s.Title
			if title == "" {
				title = s.Name
			}
			if title == "" || s.MID == "" {
				return Playlist{}, errors.New("公开歌单中含有缺少标识或标题的歌曲")
			}
			track := Track{MID: s.MID, Title: title}
			track.setArtists(s.Singer)
			if s.Type != nil {
				track.MediaMID, track.SongType = s.File.MediaMID, *s.Type
			}
			if s.Type != nil && *s.Type == 0 && s.ID > 0 && s.ID <= 4294967295 {
				track.ID = s.ID
			}
			p.Tracks = append(p.Tracks, track)
		}
		if *d.More == 0 {
			if len(p.Tracks) != expected {
				return Playlist{}, fmt.Errorf("公开歌单应有 %d 首，实际收到 %d 首，请刷新重试", expected, len(p.Tracks))
			}
			return p, nil
		}
		if len(d.Songs) == 0 || len(p.Tracks) >= expected {
			return Playlist{}, errors.New("公开歌单分页响应不一致")
		}
		if preview != nil {
			preview(p, expected)
		}
	}
	return Playlist{}, errors.New("公开歌单超出分页限制")
}
