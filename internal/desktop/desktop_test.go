package desktop

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestSongIDLaunchArguments(t *testing.T) {
	args, err := trackArgs(97773)
	want := []string{"/playbysongid", "cmd_count==1&&id_0==97773&&songtype_0==0"}
	if err != nil || !reflect.DeepEqual(args, want) {
		t.Fatalf("got %v %v", args, err)
	}
	for _, id := range []int64{0, -1} {
		if _, err := trackArgs(id); err == nil {
			t.Fatalf("accepted %d", id)
		}
	}
}

func TestPlayWaitsForMatchingPlayingTrack(t *testing.T) {
	states := []State{
		{Title: "晴天", Artist: "另一位歌手", Status: "Playing"},
		{Title: "晴天 (Live)", Artist: "甲 / 乙", Status: "Playing"},
		{Title: "晴天", Artist: "甲 / 乙", Status: "Paused"},
		{Title: "晴天", Artist: "甲 / 乙", Status: "Playing"},
	}
	calls := 0
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	err := waitForTrack(ctx, "晴天", "甲、乙", 0, func(context.Context) (State, error) {
		if calls == len(states) {
			t.Fatal("missed the expected Playing state")
		}
		s := states[calls]
		calls++
		return s, nil
	})
	if err != nil || calls != len(states) {
		t.Fatalf("got %v after %d polls", err, calls)
	}
}

func TestUnconfirmedHandoffReportsLastState(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := waitForTrack(ctx, "晴天", "周杰伦", time.Hour, func(context.Context) (State, error) {
		cancel()
		return State{Title: "另一首歌", Status: "Playing"}, nil
	})
	if !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "另一首歌") {
		t.Fatalf("got %v", err)
	}
}
