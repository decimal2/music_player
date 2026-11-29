package desktop

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"testing"
	"time"
)

func TestNoAccountKeyInChildEnv(t *testing.T) {
	source := []string{"=C:=C:\\", "QQMUSIC_API_KEY=a", "Path=b", "qqmusic_api_key=c", "XQQMUSIC_API_KEY=d"}
	want := []string{"=C:=C:\\", "Path=b", "XQQMUSIC_API_KEY=d"}
	if got := childEnv(source); !reflect.DeepEqual(got, want) {
		t.Fatal("account key was not filtered without changing unrelated variables")
	}
}

// TestMediaHelperProcess acts as an independent process during the pipe tests.
func TestMediaHelperProcess(t *testing.T) {
	if os.Getenv("MUSIC_PLAYER_HELPER_TEST") != "1" {
		return
	}
	input := bufio.NewScanner(os.Stdin)
	for input.Scan() {
		switch input.Text() {
		case "stall":
			time.Sleep(time.Hour)
		case "toggle":
			fmt.Println(`{"Status":"Paused"}`)
		default:
			fmt.Println(`{"Status":"Playing","Title":"晴天","DurationMS":123000}`)
		}
	}
	os.Exit(0)
}

func TestHelperReuseAndCancellation(t *testing.T) {
	starts := 0
	h := newHelper(func() *exec.Cmd {
		starts++
		cmd := exec.Command(os.Args[0], "-test.run=^TestMediaHelperProcess$")
		cmd.Env = append(childEnv(os.Environ()), "MUSIC_PLAYER_HELPER_TEST=1")
		return cmd
	})
	defer func() {
		if h.cmd != nil {
			h.stop()
		}
	}()
	ctx := context.Background()
	s, err := h.query(ctx, "status")
	if err != nil || s.Title != "晴天" || s.Duration != 123*time.Second {
		t.Fatalf("initial status = %#v %v", s, err)
	}
	s, err = h.query(ctx, "toggle")
	if err != nil || s.Status != "Paused" || starts != 1 {
		t.Fatalf("reuse = %#v %v starts=%d", s, err, starts)
	}
	limited, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	if _, err := h.query(limited, "stall"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unexpected stall result: %v", err)
	}
	s, err = h.query(ctx, "status")
	if err != nil || s.Status != "Playing" || starts != 2 {
		t.Fatalf("reconnect = %#v %v starts=%d", s, err, starts)
	}
}
