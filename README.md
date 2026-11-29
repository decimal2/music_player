# music_player

在 Windows PowerShell 或 Linux 终端里扫码登录 QQ 音乐，浏览个人歌单或搜索曲库，按当前账号权限播放歌曲。

## 从 Release 安装并登录

在 [GitHub Releases](https://github.com/decimal2/music_player/releases/latest) 的 **Assets** 中选择与你的系统对应的安装包。下面的两个包适用于 x86-64（Intel 或 AMD）电脑。预编译包无需安装 Go，首次安装时需要联网下载扫码依赖。

### Windows（PowerShell）

1. 安装 Python 3.10 或更高版本。播放由 mpv 完成。
2. 从上面的 Release 页面下载最新版 `music_player-windows-amd64.zip`，完整解压到你想长期存放播放器的位置。比如要装在 E 盘，就把含有 `install.ps1` 和 `music_player.exe` 的文件夹放在 `E:\music_player`。打开该文件夹，在资源管理器地址栏输入 `powershell` 并回车，然后运行：

   ```powershell
   .\install.ps1
   ```

3. 看到 `Installed` 后，播放器就安装好了。以上例为准，运行的是 `E:\music_player\music_player.exe`，扫码依赖装在 `E:\music_player\.venv`。脚本会把 `E:\music_player` 加入当前用户的 PATH，今后从任意目录打开播放器都能找到这套依赖，无需激活虚拟环境。

   ```powershell
   cd $HOME
   music_player.exe -login
   ```

4. 用手机 QQ 扫描终端二维码并确认。之后在任意目录输入 `music_player.exe` 即可打开播放器。

请保留解压目录。安装前已打开的其他终端需要重新打开。如果之前用旧安装包装到了 C 盘，可以在新打开的 PowerShell 中用 `(Get-Command music_player.exe).Source` 确认当前使用的程序路径。旧安装的数据不会自动清理，账号与播放器配置仍保存在用户配置目录中。

PowerShell 中的 `.\music_player.exe` 会打开当前目录里的同名文件。升级后也可以用完整路径启动，比如 `& "E:\music_player\music_player.exe"`。播放状态旁会显示 `[mpv]`。

### Linux（Bash 或 Zsh）

1. 下载 `music_player-linux-amd64.tar.gz`。准备 Python 3.10+ 和 venv。在 Ubuntu 24.04 上可以运行：

   ```bash
   sudo apt install python3 python3-venv
   ```

2. 在下载文件所在目录打开终端，完整解压并运行安装脚本：

   ```bash
   tar -xzf music_player-linux-amd64.tar.gz
   sh ./music_player-linux-amd64/install.sh
   export PATH="$HOME/.local/bin:$PATH"
   ```

3. 切换到其他目录，扫码登录，再启动播放器：

   ```bash
   cd ~
   music_player -login
   music_player
   ```

安装脚本会在 `~/.local/bin/music_player` 注册命令并为新终端配置 PATH。上面的 `export` 让当前终端立即生效。使用带 mpv 的包时请保留解压目录。

### 从源码安装

安装 Go 1.22+、mpv 和上述系统依赖后，在克隆的仓库根目录运行 `.\install.ps1`（Windows）或 `sh ./install.sh`（Linux）。之后按上面的步骤登录和启动。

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

歌单完整拉取后会缓存到本地，断网时仍能浏览上次同步的内容。在播放器内搜索不会覆盖当前歌单，按 Esc 可回到原来的歌单和光标位置。使用 mpv 播放时，退出播放器会同时停止播放；命令行运行 `-play N` 会等待单曲播完，按 Ctrl+C 可提前停止。

播放器会优先使用随包附带的 mpv。Windows 的 `mpv.exe` 和 `music_player.exe` 位于同一目录，Linux 的 mpv 位于解压目录下的 `mpv-runtime` 中。如果包里没有 mpv，请将系统里的 mpv 加入 PATH。无需播放时，可以用 `-list` 查看公开歌单或搜索结果。

## 开发和发布

```bash
go test -buildvcs=false ./...
python3 scripts/package.py --source
python3 scripts/package.py --target linux-amd64 --mpv-bundle /path/to/linux-mpv-runtime
python3 scripts/package.py --target windows-amd64 --mpv-bundle /path/to/windows-mpv-runtime
```

CI 在对应平台上用 `scripts/prepare_mpv.py --target` 和 `--output` 下载并校验固定版本的 mpv，再打包。传给 `--mpv-bundle` 的目录应包含目标平台的 `mpv` 或 `mpv.exe`、运行库和许可证文件。Linux 运行目录可用解包后的便携构建，根目录的 `mpv` 用 `exec` 启动实际程序，以便播放器退出时结束进程。发布前请核对该构建的对应源码和许可证。

顺序播放队列与进度条渲染修改自 go-musicfox，许可证见 `LICENSE`（[队列实现](https://github.com/go-musicfox/go-musicfox/blob/084f130d577cd3b7473f9e75c917f2cb8af4d2cb/internal/playlist/ordered.go) · [进度条渲染](https://github.com/go-musicfox/go-musicfox/blob/084f130d577cd3b7473f9e75c917f2cb8af4d2cb/internal/ui/progress_renderer.go)）。
