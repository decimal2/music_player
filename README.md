# music_player

在 Windows PowerShell 或 Linux 终端里扫码登录 QQ 音乐，浏览自己的歌单，也可以直接搜索歌单之外的歌曲。播放时使用账号可访问的音源。

## 安装一次，从任何目录启动

克隆仓库后进入仓库根目录，按系统运行安装脚本。源码安装需要 **Go 1.22+** 和 **Python 3.10+**。如果使用 GitHub Releases 的预编译包，解压整个压缩包后运行里面的安装脚本，只需准备 Python 和播放后端。

### Windows

在 PowerShell 中运行：

```powershell
.\install.ps1
music_player.exe -configure
music_player.exe
```

`-configure` 会提示粘贴**这台电脑上实际的 QQMusic.exe 完整路径**。可以从资源管理器中用“复制文件地址”，路径中含空格也可直接粘贴。程序校验文件后，将路径保存到当前用户的 `%APPDATA%\music_player\config.json`。升级客户端、移动安装目录或换盘后，重新运行一次 `music_player.exe -configure` 即可。

也可以一次填写路径，或恢复自动发现：

```powershell
music_player.exe -configure -qqmusic "E:\我的音乐软件\QQMusic.exe"
music_player.exe -configure -qqmusic auto
```

Windows 安装器将播放器放到 `%LOCALAPPDATA%\Programs\music_player` 并添加用户 PATH。安装前已经打开的其他 PowerShell 窗口可重新打开。如果使用桌面客户端播放，请在 QQ 音乐客户端也登录你要使用的账号。Windows 10 1809 及更新版本支持媒体状态回读。也可以安装 mpv，运行 `music_player.exe -backend mpv` 直接用扫码账号播放。

### Linux

准备 mpv 和 Python 的 venv 模块。例如 Ubuntu / Debian 可运行 `sudo apt install mpv python3-venv`。然后在项目根目录执行：

```bash
sh ./install.sh
export PATH="$HOME/.local/bin:$PATH"
music_player
```

播放器安装在 `~/.local/bin/music_player`。脚本会为后续终端配置 PATH，上面的 `export` 让当前 Bash 或 Zsh 立即生效。播放音频需要可用的系统音频设备。两个平台的安装脚本都会创建应用专用的 Python 环境并安装扫码组件。

## 扫码和歌单

首次启动时，终端显示二维码。用**手机 QQ** 扫描并在手机上确认。登录后，在歌单页用 ↑↓ 选择歌单、按回车打开，再选一首歌播放。以后启动会复用自己的会话。已有旧版公共歌单缓存的 Windows 用户可主动运行 `-login` 接入账号。

| 操作 | Linux 命令（Windows 将程序名换为 `music_player.exe`） |
| --- | --- |
| 重新扫码或更换账号 | `music_player -login` |
| 选择扫码应用 | `music_player -login -login-method wx`（微信）或 `music_player -login -login-method mobile`（手机 QQ 音乐） |
| 列出已登录账号的歌单 ID 和名称 | `music_player -list` |
| 打开分享歌单 | `music_player -playlist "歌单分享链接或数字 ID"` |
| 在全曲库选歌 | `music_player -search "周杰伦 晴天"` |
| 搜索后直接播放第一条结果 | `music_player -search "周杰伦 晴天" -play 1` |
| 清除本机扫码会话 | `music_player -logout` |

Linux 和 Windows 的扫码会话分别存放在当前系统用户的配置目录。Linux 使用私有目录和仅用户可读写的凭据文件，Windows 使用当前用户的 DPAPI 保护凭据。扫码授权、歌曲订阅权限和登录有效期由 QQ 音乐决定。需要重新授权时，请再次运行 `-login`。该项目通过社区维护的 SDK 接入服务。[QQMusicApi 项目](https://github.com/L-1124/QQMusicApi)

## 播放器内操作

| 按键 | 操作 |
| --- | --- |
| ↑ / ↓、Enter | 移动光标、播放选中曲目 |
| 空格、N / P | 暂停或继续、下一首或上一首 |
| S 或 /、Esc | 搜索全曲库、返回上一页 |
| L、R | 打开歌单目录、刷新当前歌单 |
| Q | 退出播放器 |

歌单列表在完整同步后写入本机缓存，断网时可浏览上一次同步的数据。搜索会保留原歌单和光标。使用 mpv 时退出会结束音频；`-play N` 会等待播放完成，可以按 Ctrl+C 提前结束。使用 Windows 桌面客户端时，终端确认客户端报告了匹配曲目后可退出，音乐继续播放。

`-backend auto` 会优先使用用户指定的桌面路径。Windows 路径优先级为本次的 `-qqmusic`、环境变量 `QQMUSIC_EXE`、用户保存的配置。其余情况下，Linux 使用 mpv；Windows 会在已登录扫码账号且有 mpv 时使用 mpv，或尝试发现已启动或注册的 QQ 音乐客户端。公开歌单和公开搜索可用 `-list` 查看；既有的 `QQMUSIC_API_KEY` 仍可用于歌单查询。

## 开发和发布

```bash
go test -buildvcs=false ./...
python3 scripts/package.py --source
python3 scripts/package.py --target linux-amd64
python3 scripts/package.py --target windows-amd64
```

顺序队列和进度显示改编自 go-musicfox，许可证见 `LICENSE`。[上游队列](https://github.com/go-musicfox/go-musicfox/blob/084f130d577cd3b7473f9e75c917f2cb8af4d2cb/internal/playlist/ordered.go) · [上游进度渲染](https://github.com/go-musicfox/go-musicfox/blob/084f130d577cd3b7473f9e75c917f2cb8af4d2cb/internal/ui/progress_renderer.go) · [Windows 客户端点播参考](https://github.com/Yotohime777/QQMusic-mcp)
