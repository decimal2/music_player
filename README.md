# music_player

在 Windows PowerShell 或 Linux 终端里扫码登录 QQ 音乐，浏览个人歌单或搜索曲库，按当前账号权限播放歌曲。

## 安装

从源码安装需要 Go 1.22+ 和 Python 3.10+，克隆仓库后在根目录运行对应系统的安装脚本。如果从 GitHub Releases 下载预编译包，完整解压后运行目录内的安装脚本即可，无需安装 Go，只需准备 Python 3.10+ 以及 mpv 或 QQ 音乐桌面客户端。

### Windows

在 PowerShell 中运行：

```powershell
.\install.ps1
music_player.exe -configure
music_player.exe
```

`-configure` 会提示输入本机 `QQMusic.exe` 的完整路径。在资源管理器中用“复制文件地址”即可直接粘贴（支持带空格的路径），确认文件有效后，路径会保存在当前用户的 `%APPDATA%\music_player\config.json`。如果之后客户端升级、移动了安装目录或更换了盘符，重新运行一次 `music_player.exe -configure` 更新路径即可。

也可以在命令行中直接指定路径，或改回自动查找客户端：

```powershell
music_player.exe -configure -qqmusic "E:\我的音乐软件\QQMusic.exe"
music_player.exe -configure -qqmusic auto
```

`install.ps1` 会将程序安装到 `%LOCALAPPDATA%\Programs\music_player` 并写入当前用户的 PATH；安装前已经打开的其他 PowerShell 窗口需要重新打开。通过桌面客户端播放时，请在 QQ 音乐客户端中也登录同一账号；Windows 10 1809 及以上版本可通过系统媒体会话读取播放状态。如果不想依赖桌面客户端，也可以安装 mpv，运行 `music_player.exe -backend mpv` 直接用扫码账号播放。

### Linux

先安装 mpv 和 Python 的 venv 模块（例如 Ubuntu / Debian 下运行 `sudo apt install mpv python3-venv`），然后在项目根目录执行：

```bash
sh ./install.sh
export PATH="$HOME/.local/bin:$PATH"
music_player
```

程序会安装到 `~/.local/bin/music_player`，安装脚本会把该目录写入 shell 配置文件供新终端使用，上面的 `export` 则让当前 Bash 或 Zsh 窗口立即生效。Windows 和 Linux 的安装脚本都会创建独立的 Python 虚拟环境来安装扫码登录依赖；Linux 下播放音频需要系统有可用的音频输出设备。

## 扫码和歌单

首次启动时，终端会显示二维码，用手机 QQ 扫描并在手机上确认即可。登录后在歌单页用 ↑↓ 选择歌单、按回车打开，再选歌播放。登录状态保存在本地，后续启动无需重新扫码。如果 Windows 上已有旧版公共歌单缓存，启动时会直接打开缓存歌单，可运行 `-login` 登录个人账号。

| 操作 | Linux 命令（Windows 将程序名换为 `music_player.exe`） |
| --- | --- |
| 重新扫码或更换账号 | `music_player -login` |
| 选择扫码应用 | `music_player -login -login-method wx`（微信）或 `music_player -login -login-method mobile`（手机 QQ 音乐） |
| 列出已登录账号的歌单 ID 和名称 | `music_player -list` |
| 打开分享歌单 | `music_player -playlist "歌单分享链接或数字 ID"` |
| 搜索曲库 | `music_player -search "周杰伦 晴天"` |
| 搜索后直接播放第一条结果 | `music_player -search "周杰伦 晴天" -play 1` |
| 退出登录并清除本机凭据 | `music_player -logout` |

扫码凭据保存在当前用户的系统配置目录下：Linux 通过私有目录和仅当前用户可读写的权限保护凭据文件，Windows 则通过当前用户的 DPAPI 加密保存。扫码登录与曲库接口基于社区维护的 [QQMusicApi 项目](https://github.com/L-1124/QQMusicApi) 实现。登录有效期和曲目播放权限取决于 QQ 音乐账号本身，授权过期后重新运行 `-login` 即可。

## 播放器内操作

| 按键 | 操作 |
| --- | --- |
| ↑ / ↓（或 J / K）、Enter | 移动光标、播放选中曲目 |
| 空格、N / P | 暂停或继续、下一首或上一首 |
| S 或 /、Esc | 搜索曲库、返回上一页 |
| L、R | 打开歌单目录、刷新当前歌单 |
| Q | 退出播放器 |

歌单完整拉取后会缓存到本地，断网时仍能浏览上次同步的内容。在播放器内搜索不会覆盖当前歌单，按 Esc 可回到原来的歌单和光标位置。使用 mpv 播放时，退出播放器会同时停止播放；命令行运行 `-play N` 会等待单曲播完，按 Ctrl+C 可提前停止。使用 Windows 桌面客户端时，终端确认客户端已开始播放目标曲目后即可退出，客户端会继续在后台播放。

默认播放模式 `-backend auto` 下，Linux 使用 mpv；Windows 会优先使用指定的桌面客户端路径（优先级依次为命令行 `-qqmusic`、环境变量 `QQMUSIC_EXE`、配置文件中保存的路径）。未指定客户端路径时，Windows 在已扫码登录且装有 mpv 的情况下会使用 mpv，否则会自动查找正在运行或已安装的 QQ 音乐客户端。无需播放时，可以用 `-list` 查看公开歌单或搜索结果；已配置的 `QQMUSIC_API_KEY` 仍可用于查询歌单。

## 开发和发布

```bash
go test -buildvcs=false ./...
python3 scripts/package.py --source
python3 scripts/package.py --target linux-amd64
python3 scripts/package.py --target windows-amd64
```

顺序播放队列与进度条渲染修改自 go-musicfox，许可证见 `LICENSE`（[队列实现](https://github.com/go-musicfox/go-musicfox/blob/084f130d577cd3b7473f9e75c917f2cb8af4d2cb/internal/playlist/ordered.go) · [进度条渲染](https://github.com/go-musicfox/go-musicfox/blob/084f130d577cd3b7473f9e75c917f2cb8af4d2cb/internal/ui/progress_renderer.go)），Windows 客户端点播参数参考了 [QQMusic-mcp](https://github.com/Yotohime777/QQMusic-mcp)。
