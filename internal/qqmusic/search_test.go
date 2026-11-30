package qqmusic

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"testing"
)

func TestSearchOutsidePlaylist(t *testing.T) {
	c := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("w") != "晴天 & Live" || r.Header.Get("Authorization") != "" {
			t.Fatalf("bad search request: %v", r.URL)
		}
		return reply(200, `{"code":0,"data":{"song":{"list":[{"songid":97773,"songmid":"abc","songname":"晴天","type":0,"singer":[{"name":"A / B","mid":"first"},{"name":"C &amp; D","mid":"second"}]},{"songid":999,"songmid":"special","songname":"特殊资源","type":111}]}}}`), nil
	})}
	list, _, err := searchPage(context.Background(), c, "晴天 & Live", 1)
	tracks := list.Tracks
	want := Track{ID: 97773, MID: "abc", Title: "晴天", Artist: "A / B / C & D",
		Artists: []Artist{{Name: "A / B", MID: "first"}, {Name: "C & D", MID: "second"}}}
	if err != nil || len(tracks) != 1 || !reflect.DeepEqual(tracks[0], want) || !reflect.DeepEqual(tracks[0].Performers(), want.Artists) {
		t.Fatalf("%+v %v", tracks, err)
	}
}

func TestSearchDistinguishesEmptyAndServiceError(t *testing.T) {
	for _, tc := range []struct {
		json   string
		failed bool
	}{
		{`{"code":0,"data":{"song":{"list":[]}}}`, false},
		{`{"code":0,"data":{}}`, true},
		{`{"code":12,"data":{"song":{"list":[]}}}`, true},
	} {
		c := &http.Client{Transport: transportFunc(func(*http.Request) (*http.Response, error) { return reply(200, tc.json), nil })}
		_, _, err := searchPage(context.Background(), c, "query", 1)
		if (err != nil) != tc.failed {
			t.Errorf("%s: %v", tc.json, err)
		}
	}
}

func TestCatalogPagination(t *testing.T) {
	for _, tc := range []struct {
		page, total, returned int
		wantMore, wantErr     bool
	}{{2, 41, 2, true, false}, {3, 41, 3, false, false}, {2, 41, 1, false, true}} {
		c := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Query().Get("p") != strconv.Itoa(tc.page) {
				t.Fatalf("wrong page %v", r.URL.Query())
			}
			return reply(200, fmt.Sprintf(`{"code":0,"data":{"song":{"curpage":%d,"totalnum":%d,"list":[{"songid":8,"songmid":"a","strMediaMid":"file-a","songname":"A","type":0}]}}}`, tc.returned, tc.total)), nil
		})}
		p, more, err := searchPage(context.Background(), c, "test", tc.page)
		if (err != nil) != tc.wantErr || more != tc.wantMore || err == nil && (len(p.Tracks) != 1 || p.Tracks[0].MediaMID != "file-a") {
			t.Fatalf("page=%d %+v %v %v", tc.page, p, more, err)
		}
	}
}
