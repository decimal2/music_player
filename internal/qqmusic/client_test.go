package qqmusic

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func reply(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
}

func TestFetchOrderedPages(t *testing.T) {
	n := 0
	client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != playlistAPI || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer test" {
			t.Fatal("bad request")
		}
		var body struct {
			Params struct {
				ID   int64 `json:"dissId"`
				Page int   `json:"page"`
			}
			Comm struct {
				Version string `json:"skill_version"`
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body.Params.ID != 42 || body.Comm.Version != skillVersion || body.Params.Page != n {
			t.Fatalf("incorrect body: %+v", body)
		}
		n++
		switch n {
		case 1:
			return reply(200, `{"dissId":42,"dissName":"test","totalNum":2,"hasMore":true,"trackList":[{"songMid":"b","songName":"晚风","singerName":"歌手"}]}`), nil
		case 2:
			return reply(200, `{"dissId":42,"dissName":"test","totalNum":2,"hasMore":false,"trackList":[{"songMid":"a","songName":"A"}]}`), nil
		default:
			t.Fatal("requested extra page")
			return nil, nil
		}
	})}
	p, err := fetch(context.Background(), client, "test", 42)
	if err != nil || p.ID != 42 || p.Name != "test" || len(p.Tracks) != 2 || p.Tracks[0] != (Track{MID: "b", Title: "晚风", Artist: "歌手"}) || p.Tracks[1].MID != "a" {
		t.Fatalf("%+v, %v", p, err)
	}
}

func TestFetchRejectsInvalidSnapshots(t *testing.T) {
	for _, body := range []string{
		`{}`, `{"dissId":43,"dissName":"other"}`,
		`{"dissId":42,"dissName":"x","hasMore":true,"trackList":[]}`,
		`{"dissId":42,"dissName":"x","totalNum":3,"trackList":[]}`,
		`{"ret":0,"sub_ret":1,"msg":"failure"}`,
	} {
		client := &http.Client{Transport: transportFunc(func(*http.Request) (*http.Response, error) { return reply(200, body), nil })}
		if p, err := fetch(context.Background(), client, "test", 42); err == nil || p.ID != 0 {
			t.Fatalf("accepted %s", body)
		}
	}
}

func TestFetchRealEmptyAndMidPageFailure(t *testing.T) {
	calls := 0
	client := &http.Client{Transport: transportFunc(func(*http.Request) (*http.Response, error) {
		calls++
		switch calls {
		case 1:
			return reply(200, `{"dissId":42,"dissName":"empty","totalNum":0,"trackList":null}`), nil
		case 2:
			return reply(200, `{"dissId":42,"dissName":"two","totalNum":2,"hasMore":true,"trackList":[{"songMid":"1","songName":"one"}]}`), nil
		default:
			return reply(200, `{"ret":11534343,"msg":"unauthorized"}`), nil
		}
	})}
	if p, err := fetch(context.Background(), client, "test", 42); err != nil || p.ID != 42 || len(p.Tracks) != 0 {
		t.Fatalf("empty invalid: %+v, %v", p, err)
	}
	if p, err := fetch(context.Background(), client, "test", 42); !errors.Is(err, ErrAuthorization) || len(p.Tracks) != 0 || p.ID != 0 {
		t.Fatalf("partial result: %+v, %v", p, err)
	}
}

func TestResolveIDByMID(t *testing.T) {
	for _, test := range []struct {
		body     string
		expected int64
	}{
		{`{"code":0,"songinfo":{"code":0,"data":{"track_info":{"id":97773,"mid":"0039MnYb0qxYhV","type":0}}}}`, 97773},
		{`{"code":0,"songinfo":{"code":0,"data":{"track_info":{"id":97773,"mid":"other","type":0}}}}`, 0},
		{`{"code":0,"songinfo":{"code":0,"data":{"track_info":{"id":97773,"mid":"0039MnYb0qxYhV","type":111}}}}`, 0},
	} {
		client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host != "u.y.qq.com" || r.Header.Get("Authorization") != "" || !strings.Contains(r.URL.Query().Get("data"), "0039MnYb0qxYhV") {
				t.Fatal("unexpected request")
			}
			return reply(200, test.body), nil
		})}
		id, err := resolveID(context.Background(), client, Track{MID: "0039MnYb0qxYhV"})
		if id != test.expected || (err == nil) != (id != 0) {
			t.Fatalf("%d, %v", id, err)
		}
	}
}

func TestPlaylistInput(t *testing.T) {
	for _, s := range []string{"123", " 123 ", "https://y.qq.com/n/ryqq_v2/playlist/123",
		"分享歌单 https://i2.y.qq.com/a/playlist/123 《歌单》", "https://i.y.qq.com/n2/m/share/details/taoge.html?id=123"} {
		if id, err := ParsePlaylistID(s); err != nil || id != 123 {
			t.Errorf("%q: %d, %v", s, id, err)
		}
	}
	for _, s := range []string{"", "0", "-4", "+123", "https://evil.test/playlist/123", "https://noty.qq.com/playlist/123",
		"https://y.qq.com/n/ryqq_v2/songDetail/123", "https://y.qq.com@evil.test/playlist/123", "999999999999999999999999"} {
		if _, err := ParsePlaylistID(s); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
}

func TestShortLink(t *testing.T) {
	for _, dest := range []string{"https://y.qq.com/n/ryqq/playlist/123", "https://evil.test/?id=123"} {
		calls := 0
		tr := transportFunc(func(req *http.Request) (*http.Response, error) {
			calls++
			if req.URL.Host != "c6.y.qq.com" || req.Header.Get("Authorization") != "" {
				t.Fatal("unexpected outbound request")
			}
			r := reply(302, "")
			r.Header.Set("Location", dest)
			return r, nil
		})
		id, err := resolvePlaylistInput(context.Background(), "https://c6.y.qq.com/base/fcgi-bin/u?__=example", tr)
		if calls != 1 || (err == nil) != (id == 123) || (id == 123) != strings.Contains(dest, "y.qq.com") {
			t.Fatalf("%s: %d, %v", dest, id, err)
		}
	}
}

func TestPublicPlaylistOffsetsAndOrder(t *testing.T) {
	calls := 0
	client := &http.Client{Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "u.y.qq.com" || req.Header.Get("Authorization") != "" {
			t.Fatal("unexpected endpoint or authentication")
		}
		var request struct {
			List struct {
				Param struct {
					Offset int   `json:"song_begin"`
					ID     int64 `json:"disstid"`
				}
			}
		}
		if err := json.Unmarshal([]byte(req.URL.Query().Get("data")), &request); err != nil {
			t.Fatal(err)
		}
		if request.List.Param.Offset != calls || request.List.Param.ID != 42 {
			t.Fatal("incorrect pagination")
		}
		calls++
		switch calls {
		case 1:
			return reply(200, `{"code":0,"list":{"code":0,"data":{"code":0,"total_song_num":2,"hasmore":1,"dirinfo":{"id":42,"title":"歌单"},"songlist":[{"id":12,"type":0,"mid":"z","title":"版 A","singer":[{"name":"甲"},{"name":"乙"}]}]}}}`), nil
		case 2:
			return reply(200, `{"code":0,"list":{"code":0,"data":{"code":0,"total_song_num":2,"hasmore":0,"dirinfo":{"id":42,"title":"歌单"},"songlist":[{"id":100,"type":111,"mid":"s","name":"铃声"}]}}}`), nil
		default:
			t.Fatal("too many pages")
			return nil, nil
		}
	})}
	p, err := fetch(context.Background(), client, "", 42)
	if err != nil || len(p.Tracks) != 2 || p.Tracks[0] != (Track{ID: 12, MID: "z", Title: "版 A", Artist: "甲 / 乙"}) || p.Tracks[1].ID != 0 {
		t.Fatalf("%+v, %v", p, err)
	}
}
