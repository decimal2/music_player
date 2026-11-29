package qqmusic

import (
	"context"
	"net/http"
	"testing"
)

func TestSearchOutsidePlaylist(t *testing.T) {
	c := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("w") != "晴天 & Live" || r.Header.Get("Authorization") != "" {
			t.Fatalf("bad search request: %v", r.URL)
		}
		return reply(200, `{"code":0,"data":{"song":{"list":[{"songid":97773,"songmid":"abc","songname":"晴天","type":0,"singer":[{"name":"甲"},{"name":"乙"}]},{"songid":999,"songmid":"special","songname":"特殊资源","type":111}]}}}`), nil
	})}
	tracks, err := search(context.Background(), c, "晴天 & Live")
	if err != nil || len(tracks) != 1 || tracks[0] != (Track{ID: 97773, MID: "abc", Title: "晴天", Artist: "甲 / 乙"}) {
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
		_, err := search(context.Background(), c, "query")
		if (err != nil) != tc.failed {
			t.Errorf("%s: %v", tc.json, err)
		}
	}
}
