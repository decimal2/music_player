package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"music_player/internal/profile"
)

func executablePath(s string) (string, error) {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		s = s[1 : len(s)-1]
	}
	if !filepath.IsAbs(s) || !strings.EqualFold(filepath.Base(s), "QQMusic.exe") {
		return "", errors.New("请输入 QQMusic.exe 的完整路径（含文件名）")
	}
	st, err := os.Stat(s)
	if err != nil {
		return "", fmt.Errorf("无法访问 QQ 音乐客户端，请检查路径: %w", err)
	}
	if !st.Mode().IsRegular() {
		return "", errors.New("所选路径不是可执行文件")
	}
	return filepath.Clean(s), nil
}

func configure(root, raw string, in io.Reader, out io.Writer) error {
	if raw == "" {
		if cfg, err := profile.ReadSettings(root); err == nil && cfg.DesktopExecutable != "" {
			fmt.Fprintf(out, "当前路径：%s\n", safeText(cfg.DesktopExecutable))
		}
		fmt.Fprintln(out, `完整路径包括盘符、文件夹和文件名。例如 D:\软件\QQ音乐\QQMusic.exe`)
		fmt.Fprintln(out, "在文件资源管理器中找到你电脑上的 QQMusic.exe，按住 Shift 右键点击文件，选择「复制为路径」。")
		fmt.Fprint(out, "请粘贴复制的路径（输入 auto 恢复自动发现，直接回车取消）：")
		line, err := bufio.NewReader(in).ReadString('\n')
		if err != nil && !(err == io.EOF && len(line) > 0) {
			return err
		}
		raw = strings.TrimSpace(line)
		if raw == "" {
			return nil
		}
	}
	var cfg profile.Settings
	if !strings.EqualFold(raw, "auto") {
		path, err := executablePath(raw)
		if err != nil {
			return err
		}
		cfg.DesktopExecutable = path
	}
	if err := profile.SaveSettings(root, cfg); err != nil {
		return err
	}
	fmt.Fprintln(out, "设置已保存到", filepath.Join(root, "config.json"))
	return nil
}
