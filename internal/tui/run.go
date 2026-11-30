// Package tui provides the keyboard-driven playlist view.
package tui

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

func Run(ctx context.Context, a *App) error {
	if a == nil || a.Callbacks.Load == nil || a.Callbacks.Play == nil || a.Callbacks.Toggle == nil || a.Callbacks.Status == nil {
		return errors.New("播放器未配置完整的歌单与播放接口")
	}
	restore, err := openTerminal()
	if err != nil {
		return err
	}
	defer restore()
	ctx, cancel := context.WithCancel(ctx)
	c := newController(ctx, a)
	defer func() {
		cancel()
		c.work.Wait()
	}()
	chars := make(chan rune, 64)
	inputErr := make(chan error, 1)
	go readInput(ctx, os.Stdin, chars, inputErr)
	fmt.Fprint(os.Stdout, "\x1b[?1049h\x1b[?25l")
	defer fmt.Fprint(os.Stdout, "\x1b[?25h\x1b[?1049l")
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var seq string
	var escTick <-chan time.Time
	last := ""
	playerEvents := a.Updates
	if a.LoginRequired {
		c.startLogin()
	} else {
		c.startLibrary()
	}
	c.poll()
	for {
		w, h := dimensions()
		frame := c.view(w, h)
		if frame != last {
			if _, err := fmt.Fprint(os.Stdout, frame); err != nil {
				return err
			}
			last = frame
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-inputErr:
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		case r := <-chars:
			// Esc immediately followed by a shortcut is two key presses.
			// Do not swallow the shortcut while waiting for a CSI sequence.
			if seq == "\x1b" && r != '[' && r != 'O' {
				c.key("esc")
				seq = ""
			}
			k := decodeKey(&seq, r)
			if seq != "" {
				escTick = time.After(85 * time.Millisecond)
			} else {
				escTick = nil
			}
			if k != "" && c.key(k) {
				return nil
			}
		case <-escTick:
			if seq == "\x1b" {
				c.key("esc")
			}
			seq = ""
			escTick = nil
		case update := <-c.updates:
			update()
		case _, ok := <-playerEvents:
			if !ok {
				playerEvents = nil
			}
			c.statusChanged()
		case <-tick.C:
			if playerEvents == nil {
				c.poll()
			}
		}
	}
}
func readInput(ctx context.Context, r io.Reader, out chan<- rune, done chan<- error) {
	reader := bufio.NewReader(r)
	for {
		ch, _, err := reader.ReadRune()
		if err != nil {
			done <- err
			return
		}
		select {
		case out <- ch:
		case <-ctx.Done():
			return
		}
	}
}
func decodeKey(seq *string, r rune) string {
	if *seq != "" {
		*seq += string(r)
		switch *seq {
		case "\x1b[", "\x1bO":
			return ""
		case "\x1b[A", "\x1bOA":
			*seq = ""
			return "up"
		case "\x1b[B", "\x1bOB":
			*seq = ""
			return "down"
		case "\x1b[C", "\x1bOC":
			*seq = ""
			return "right"
		case "\x1b[D", "\x1bOD":
			*seq = ""
			return "left"
		}
		// Consume optional CSI parameters together. An unsupported modified
		// arrow must not insert its digits or final byte in the text field.
		if strings.HasPrefix(*seq, "\x1b[") && r >= 0x20 && r <= 0x3f && len(*seq) < 32 {
			return ""
		}
		*seq = ""
		return ""
	}
	switch r {
	case '\x1b':
		*seq = "\x1b"
		return ""
	case '\t':
		return "tab"
	case '\r', '\n':
		return "enter"
	case '\x7f', '\b':
		return "backspace"
	}
	return string(r)
}
