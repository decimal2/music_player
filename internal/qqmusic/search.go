package qqmusic

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"
)

// Search the QQ Music public song catalog. The numeric IDs in these results
// identify individual recordings and can be dispatched to the desktop client.
func Search(ctx context.Context, keyword string) ([]Track, error) {
	return search(ctx, apiClient, keyword)
}

func search(ctx context.Context, c *http.Client, keyword string) ([]Track, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" || utf8.RuneCountInString(keyword) > 200 {
		return nil, errors.New("请输入 1 至 200 个字符的歌名或歌手名")
	}
	q := url.Values{"format": {"json"}, "p": {"1"}, "n": {"20"}, "w": {keyword}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://c.y.qq.com/soso/fcgi-bin/client_search_cp?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Referer", "https://y.qq.com/")
	var result struct {
		Code *int
		Data struct {
			Song struct {
				List *[]struct {
					ID     int64  `json:"songid"`
					MID    string `json:"songmid"`
					Title  string `json:"songname"`
					Type   *int
					Singer []struct{ Name string }
				}
			}
		}
	}
	if err := readJSON(c, req, &result); err != nil {
		return nil, fmt.Errorf("全曲库搜索失败: %w", err)
	}
	if result.Code == nil || *result.Code != 0 || result.Data.Song.List == nil {
		return nil, errors.New("QQ 音乐未返回有效的歌曲搜索结果")
	}
	var tracks []Track
	for _, row := range *result.Data.Song.List {
		if row.ID <= 0 || row.ID > 4294967295 || row.MID == "" || row.Title == "" || row.Type == nil || *row.Type != 0 {
			continue
		}
		var artists []string
		for _, a := range row.Singer {
			if a.Name != "" {
				artists = append(artists, html.UnescapeString(a.Name))
			}
		}
		tracks = append(tracks, Track{ID: row.ID, MID: row.MID, Title: html.UnescapeString(row.Title), Artist: strings.Join(artists, " / ")})
	}
	return tracks, nil
}
