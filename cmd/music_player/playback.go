package main

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"music_player/internal/account"
	"music_player/internal/qqmusic"
	"music_player/internal/streamplayer"
)

// Keep only the next recording, only in memory. A cache hit must still belong
// to the credential currently on disk (including when another terminal logs out).
type nextStream struct {
	session  [32]byte
	mid, url string
	expires  time.Time
}

type streamKey struct {
	session [32]byte
	mid     string
}
type lookup struct {
	done chan struct{}
	url  string
	err  error
}

type playback struct {
	*streamplayer.Player
	mu      sync.Mutex
	next    nextStream
	flights map[streamKey]*lookup
	resolve func(context.Context, qqmusic.Track) (string, error)
	client  *account.StreamClient
}

func newPlayback() *playback {
	client := account.NewStreamClient()
	return &playback{Player: streamplayer.New(), flights: make(map[streamKey]*lookup), resolve: client.Stream, client: client}
}

func (p *playback) Stop() {
	p.Player.Stop()
	p.client.Reset()
	p.mu.Lock()
	p.next = nextStream{}
	p.mu.Unlock()
}
func (p *playback) Close() { p.Player.Close(); p.client.Close() }

// A manual selection and the speculative next-track request can overlap.
// Share the authorized lookup. If its owner was superseded the surviving caller retries.
func (p *playback) stream(ctx context.Context, session [32]byte, t qqmusic.Track) (string, error) {
	key := streamKey{session, t.MID}
	for ctx.Err() == nil {
		p.mu.Lock()
		running := p.flights[key]
		if running == nil {
			running = &lookup{done: make(chan struct{})}
			p.flights[key] = running
			p.mu.Unlock()
			running.url, running.err = p.resolve(ctx, t)
			p.mu.Lock()
			delete(p.flights, key)
			close(running.done)
			p.mu.Unlock()
			return running.url, running.err
		}
		p.mu.Unlock()
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-running.done:
			if !errors.Is(running.err, context.Canceled) && !errors.Is(running.err, context.DeadlineExceeded) {
				return running.url, running.err
			}
		}
	}
	return "", ctx.Err()
}

func (p *playback) prefetch(ctx context.Context, t qqmusic.Track) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	session, err := account.StreamSession(ctx)
	if err != nil || t.MID == "" {
		return
	}
	url, err := p.stream(ctx, session, t)
	if err != nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if ctx.Err() == nil {
		p.next = nextStream{session: session, mid: t.MID, url: url, expires: time.Now().Add(5 * time.Minute)}
	}
}

func (p *playback) takeNext(session [32]byte, mid string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if time.Now().After(p.next.expires) || p.next.session != session {
		p.next = nextStream{}
	}
	if mid == "" || mid != p.next.mid {
		return ""
	}
	url := p.next.url
	p.next = nextStream{}
	return url
}

func (p *playback) play(ctx context.Context, t qqmusic.Track, stage func(string)) error {
	session, err := account.StreamSession(ctx)
	if err != nil {
		return err
	}
	url := p.takeNext(session, t.MID)
	if url != "" {
		// A CDN may retire a cached URL before our short expiry. Resolve again
		// once through the account API if that address cannot be opened.
		if err := p.open(ctx, url, t, stage); err == nil || ctx.Err() != nil {
			return err
		}
		if stage != nil {
			stage("正在重新获取播放地址")
		}
	}
	urlCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	url, err = p.stream(urlCtx, session, t)
	cancel()
	if err != nil {
		return fmt.Errorf("获取播放地址失败：%w", err)
	}
	return p.open(ctx, url, t, stage)
}

func (p *playback) open(ctx context.Context, url string, t qqmusic.Track, stage func(string)) error {
	if err := p.PlayWithStages(ctx, url, t, stage); err != nil {
		return fmt.Errorf("mpv 开始播放失败：%w", err)
	}
	return nil
}
