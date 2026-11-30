package qqmusic

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"
)

const searchPageSize = 20

// SearchPage reads one page from the public recording catalog. hasMore uses raw
// row counts because unsupported media rows are omitted from the player.
func SearchPage(ctx context.Context, keyword string, page int) (Playlist, bool, error) {
	return searchPage(ctx, apiClient, keyword, page)
}
func searchPage(ctx context.Context, c *http.Client, keyword string, page int) (Playlist, bool, error) {
	var list Playlist
	if page < 1 || page > 10000 {
		return list, false, errors.New("无效的搜索页码")
	}
	keyword = strings.TrimSpace(keyword)
	if keyword == "" || utf8.RuneCountInString(keyword) > 200 {
		return list, false, errors.New("请输入 1 至 200 个字符的歌名或歌手名")
	}
	q := url.Values{"format": {"json"}, "p": {strconv.Itoa(page)}, "n": {strconv.Itoa(searchPageSize)}, "w": {keyword}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://c.y.qq.com/soso/fcgi-bin/client_search_cp?"+q.Encode(), nil)
	if err != nil {
		return list, false, err
	}
	req.Header.Set("Referer", "https://y.qq.com/")
	var result struct {
		Code *int
		Data struct {
			Song struct {
				Total *int `json:"totalnum"`
				Page  *int `json:"curpage"`
				List  *[]struct {
					ID       int64  `json:"songid"`
					MID      string `json:"songmid"`
					Title    string `json:"songname"`
					MediaMID string `json:"strMediaMid"`
					Type     *int
					Singer   []Artist
				}
			}
		}
	}
	if err := readJSON(c, req, &result); err != nil {
		return list, false, fmt.Errorf("全曲库搜索失败: %w", err)
	}
	if result.Code == nil || *result.Code != 0 || result.Data.Song.List == nil {
		return list, false, errors.New("QQ 音乐未返回有效的歌曲搜索结果")
	}
	if n := result.Data.Song.Page; n != nil && *n != page {
		return list, false, errors.New("QQ 音乐返回的搜索页码不匹配")
	}
	list.Name = "搜索 · " + keyword
	for _, row := range *result.Data.Song.List {
		if row.ID <= 0 || row.ID > 4294967295 || row.MID == "" || row.Title == "" || row.Type == nil || *row.Type != 0 {
			continue
		}
		for i := range row.Singer {
			row.Singer[i].Name = html.UnescapeString(row.Singer[i].Name)
		}
		track := Track{MediaMID: row.MediaMID, ID: row.ID, MID: row.MID, Title: html.UnescapeString(row.Title)}
		track.setArtists(row.Singer)
		list.Tracks = append(list.Tracks, track)
	}
	rows := len(*result.Data.Song.List)
	more := rows >= searchPageSize
	if n := result.Data.Song.Total; n != nil {
		more = rows > 0 && (page-1)*searchPageSize+rows < *n
	}
	return list, more, nil
}
