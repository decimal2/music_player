# music_player

终端里的 QQ 音乐播放器，支持 Windows PowerShell 和 Linux。扫码登录后可以浏览个人歌单、搜索曲库，播放当前账号有权限听的歌。

## 快速开始（免安装）

下载对应系统的免安装包。两个包都带有 mpv、Python 和扫码所需的依赖，完整解压后即可启动。[v0.1.0 发布页](https://github.com/decimal2/music_player/releases/tag/v0.1.0)

| 系统 | 文件 |
| --- | --- |
| Windows x64 | [下载 Windows ZIP](https://github.com/decimal2/music_player/releases/download/v0.1.0/music_player-windows-amd64.zip) |
| Linux x86-64 | [下载 Linux tar.gz](https://github.com/decimal2/music_player/releases/download/v0.1.0/music_player-linux-amd64.tar.gz) |

**Windows**　完整解压 ZIP，在解压后的文件夹里双击 **`music_player.exe`**。也可以在这个文件夹的 PowerShell 中运行以下命令。

```powershell
.\music_player.exe
```

**Linux**　在下载目录打开终端，运行以下命令解压并启动。

```bash
tar -xzf music_player-linux-amd64.tar.gz
cd music_player-linux-amd64
./music_player
```

首次启动会在播放器里显示二维码。用手机 QQ 扫码并确认后，就可以选歌单、按回车播放。登录状态会保存在本机。请保留整个解压目录，登录、同步和播放时需要联网。

**更新已有版本**　按 `Q` 退出播放器，重新下载上表中的包，将整个包解压到原位置并覆盖同名文件，再启动即可。有效的登录会话可以继续使用。新旧包的版本号都可能是 `v0.1.0`，在解压目录运行 `.\music_player.exe --version`（Windows）或 `./music_player --version`（Linux），可以查看构建提交和实际启动路径。

### 在任意目录用命令启动（可选）

如果希望在其他目录也能直接输入程序名，在**解压目录**运行一次对应的脚本即可。使用免安装包时，这一步仅用于注册命令。

**Windows PowerShell**

```powershell
.\install.ps1
cd $HOME
music_player.exe
```

脚本将解压目录加入当前用户的 PATH。其他已经打开的 PowerShell 窗口需要重开。运行 `music_player.exe --version` 可以核对版本和实际启动路径。

**Linux（Bash 或 Zsh）**

```bash
sh ./install.sh
export PATH="$HOME/.local/bin:$PATH"
cd ~
music_player
```

脚本会创建指向解压目录的 `~/.local/bin/music_player`。上面的 `export` 让当前终端立即找到它。

## 扫码和歌单

按 `L` 打开歌单目录，用 ↑↓ 选中歌单，按回车打开，再选一首歌按回车播放。要打开别人分享的歌单，选中目录末尾的“+ 打开新的歌单”，按回车，粘贴分享链接或输入数字 ID，再按回车。

按 `S` 可以搜索整个曲库。输入歌名或歌手名（例如“周杰伦 晴天”），按回车搜索，再选一首歌按回车播放。要切换账号，按 `U` 重新扫码。二维码过期时按 `R` 刷新。

在歌单、单曲搜索结果或播放队列里，可以直接检索一行中的歌名或某位署名艺人。下面以 `Triple Threat · 三Z-STUDIO / HOYO-MiX` 为例，每项操作都从整行选中时开始。

| 操作 | 结果 |
| --- | --- |
| 直接按回车 | 播放《Triple Threat》 |
| 按 `←`，再按回车 | 用歌名 `Triple Threat` 搜索单曲 |
| 按一次 `→`，再按回车 | 打开三Z-STUDIO 的作品 |
| 连按两次 `→`，再按回车 | 打开 HOYO-MiX 的作品 |

`【】` 标出当前选中的名字。进入作品或搜索结果后，按 `Esc` 回到原来的位置。横向选中名字时，按 `Esc` 可取消选择。旧歌单缓存如果只有艺人姓名，回车会按该姓名搜索单曲。查看结果时会继续播放原队列。

扫码凭据存在当前用户的系统配置目录里：Linux 下通过私有目录和仅当前用户可读写的权限来保护凭据文件，Windows 下则用当前用户的 DPAPI 加密存储。扫码登录和曲库接口基于社区维护的 [QQMusicApi 项目](https://github.com/L-1124/QQMusicApi) 实现。登录能维持多久、哪些歌能播都取决于 QQ 音乐账号本身，授权过期后可以直接在播放器内重新扫码。

## 播放器内操作

| 按键 | 操作 |
| --- | --- |
| ↑ / ↓（或 J / K）、Enter | 移动光标、播放选中曲目 |
| ← / →、Enter | 选择歌名或某位署名艺人，搜索歌名或查看艺人作品 |
| 空格、N / P | 暂停或继续、下一首或上一首 |
| S 或 /、Tab、Esc | 打开搜索，切换单曲 / 歌单 / 专辑 / 用户，返回上一页 |
| V | 查看当前播放队列，回车点播其中一首，Esc 回到之前的页面 |
| L、R | 打开歌单目录、刷新当前歌单 |
| M，或在搜索结果末行按 ↓ | 加载更多搜索结果 |
| U、? | 扫码登录或切换账号、查看快捷键 |
| X | 取消正在等待的点播 |
| Q 或 Ctrl+C | 停止播放并退出 |

回车点播时，播放器会用所选歌曲所在的列表建立队列。比如正在播放歌单里的 FOCUS，这时按 S 搜歌，按 N 仍会播原歌单的下一首。按 V 可以看到队列来源、当前曲目和顺序。在搜索结果中选一首回车，成功起播后，N/P 和曲终续播就会沿着这份搜索结果走。浏览、刷新和返回页面都保留已有队列。

`>` 是选中行，`▶` 标记当前曲目。播放栏会显示 mpv 确认的曲目和进度，点播另一首时会单独显示待播曲目，并记录取授权地址、建立或复用 mpv 的 IPC 连接、等待音频起播各花了多少时间。连续点播时，最后一次选择生效。播放器会复用当前账号的取流进程和 mpv，并在后台预取队列下一首的授权地址。完整歌单会缓存在本地，之后打开时可以边浏览边刷新。

播放器优先调用随包附带的 mpv（Windows 的 `mpv.exe` 和 `music_player.exe` 在同一目录，Linux 的在解压目录的 `mpv-runtime` 里）。从源码运行时也可以使用 PATH 中的 mpv。

### 点播后等待较久

Windows 和 Linux 现在都给 mpv 最多 25 秒打开音源并确认起播。点播失败时，播放栏会显示最后确认的步骤，以及 mpv 报告的网络或音频设备错误。等待时可以按 `X` 取消，也可以直接点另一首。

如果提示“等待加载完成超时”，说明 mpv 已开始打开音源。Linux 用户遇到“音频已加载，等待 mpv 确认起播超时”时，可以在解压目录离线测试本机的音频输出。

```bash
timeout -k 1s 8s ./mpv-runtime/mpv --no-config --no-video --demuxer=rawaudio --length=1 /dev/zero
```

命令会播放一秒静音。正常时会显示 `AO:` 和 `Exiting... (End of file)`。如果卡住或报音频设备错误，先检查 Linux 的音频输出。使用 WSL 时，可以运行 `pactl info` 检查终端能否连接 WSLg 的音频服务。

## 开发和发布

### 从源码安装

装好 Go 1.22+、mpv、Python 3.10+ 和 venv 模块后，在克隆下来的仓库根目录运行 `.\install.ps1`（Windows）或 `sh ./install.sh`（Linux），装完按同样的方式扫码登录和启动。

### 构建免安装包

```bash
go test -buildvcs=false ./...
# 例：在 Linux x86-64 上构建可解压运行的安装包
python3 scripts/prepare_mpv.py --target linux-amd64 --output dist/mpv-runtime
python3 scripts/prepare_python.py --target linux-amd64 --output dist/python-runtime
python3 scripts/package.py --target linux-amd64 --mpv-bundle dist/mpv-runtime --python-bundle dist/python-runtime
```

如需单独生成源码归档，可运行 `python3 scripts/package.py --source`。Windows x86-64 在对应系统上使用目标名 `windows-amd64`。CI 分别在 Windows 和 Linux 上构建安装包，解压后检查扫码组件、版本信息和随包 mpv 的切歌、暂停及曲终事件。两个运行时的构建来源随包提供。

播放队列与浏览页面的分离、搜索分类和界面内扫码参考了 [qmtui](https://github.com/Viemean/qmtui)。顺序播放的边界处理和进度条渲染改写自 go-musicfox，许可证见 `LICENSE`（[队列实现](https://github.com/go-musicfox/go-musicfox/blob/084f130d577cd3b7473f9e75c917f2cb8af4d2cb/internal/playlist/ordered.go) · [进度条渲染](https://github.com/go-musicfox/go-musicfox/blob/084f130d577cd3b7473f9e75c917f2cb8af4d2cb/internal/ui/progress_renderer.go)）。
