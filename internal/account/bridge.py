"""Private stdin/stdout protocol used by the Go player and its installed venv."""
import asyncio
import base64
import json
import logging
import sys
from urllib.parse import urljoin, urlsplit

logging.disable(logging.CRITICAL)


def send(**message):
    # ASCII JSON is independent of the user's Windows console code page.
    print(json.dumps(message, ensure_ascii=True, separators=(",", ":")), flush=True)


class PublicError(Exception):
    """A diagnostic safe to display on the terminal."""


async def login(client, method):
    from qqmusic_api.models.login import QRLoginType, QRCodeLoginEvents

    kind = QRLoginType(method)
    qr = await asyncio.wait_for(client.login.get_qrcode(kind), timeout=25)
    send(qr=base64.b64encode(qr.data).decode("ascii"))
    if kind == QRLoginType.MOBILE:
        events = client.login.checking_mobile_qrcode(qr, asyncio.get_running_loop().time() + 175)
    else:
        async def poll():
            while True:
                yield await asyncio.wait_for(client.login.check_qrcode(qr), timeout=45)
                await asyncio.sleep(2)
        events = poll()

    scanned = False
    async for update in events:
        if update.event == QRCodeLoginEvents.DONE and update.credential and update.credential.is_valid():
            return update.credential.model_dump(by_alias=True)
        if update.event == QRCodeLoginEvents.CONF and not scanned:
            send(scanned=True)
            scanned = True
        if update.event == QRCodeLoginEvents.REFUSE:
            raise PublicError("手机上已取消登录")
        if update.event == QRCodeLoginEvents.TIMEOUT:
            raise PublicError("二维码已过期，请重新扫码")
    raise PublicError("二维码会话已结束，请重新扫码")


async def playlists(client, credential):
    created = await client.user.get_created_songlist(credential.musicid)
    choices = {p.id: p.title for p in created.playlists if p.id > 0 and not p.invalid}
    if not created.finished and created.total > len(created.playlists):
        raise PublicError("QQ 音乐未返回完整的自建歌单列表")
    if credential.encrypt_uin:
        fav_request = client.user.get_fav_songlist(credential.encrypt_uin, num=50)
        async for p in fav_request.iter_items():
            if p.id > 0:
                choices.setdefault(p.id, p.title)
    return [{"ID": i, "Name": name} for i, name in choices.items()]


async def fetch(client, playlist_id):
    tracks = []
    expected = None
    pages = client.songlist.get_detail(playlist_id, num=100).paginate()
    async for page in pages:
        if page.code != 0 or page.subcode != 0:
            raise PublicError(f"歌单暂时不可访问（QQ 音乐返回 {page.code}/{page.subcode}）")
        if page.info.id != playlist_id:
            raise PublicError("QQ 音乐返回的歌单编号不匹配")
        if expected is None:
            expected, name = page.total, page.info.title
        if expected != page.total or (page.hasmore and not page.songs):
            raise PublicError("同步期间歌单发生变化，请刷新重试")
        for song in page.songs:
            if not song.mid or not (song.title or song.name):
                raise PublicError("歌单曲目信息不完整")
            tracks.append({"MID": song.mid, "ID": song.id if song.type == 0 else 0,
                           "Title": song.title or song.name,
                           "Artist": " / ".join(s.name for s in song.singer if s.name)})
        if not page.hasmore:
            if len(tracks) != expected:
                raise PublicError("歌单返回的曲目数与总数不一致")
            return {"ID": playlist_id, "Name": name, "Tracks": tracks}
    raise PublicError("歌单分页未完成")


async def stream(client, mid):
    from qqmusic_api.modules.song import SongFileInfo, SongFileType

    track = (await client.song.get_detail(mid)).track
    if track.mid != mid:
        raise PublicError("歌曲编号不匹配")
    info = SongFileInfo(mid=mid, song_type=track.type, media_mid=track.file.media_mid or None)
    urls = await client.song.get_song_urls([info], file_type=SongFileType.MP3_128)
    if not urls.data or urls.data[0].mid != mid:
        raise PublicError("QQ 音乐没有返回这首歌的播放地址")
    item = urls.data[0]
    if item.result or not item.purl:
        raise PublicError(f"当前账号无法播放这首歌（QQ 音乐返回 {item.result}）")
    base = "https://isure.stream.qqmusic.qq.com/"
    if not urlsplit(item.purl).netloc:
        # The CDN lookup is optional once QQ Music has authorized the file.
        # Use the default HTTPS host if dispatch cannot answer promptly.
        try:
            cdns = (await asyncio.wait_for(client.song.get_cdn_dispatch(), timeout=2)).sip
            base = next((host for host in cdns if host.startswith("https://")), base)
        except asyncio.TimeoutError:
            pass
    uri = urljoin(base, item.purl)
    host = urlsplit(uri).hostname or ""
    if urlsplit(uri).scheme != "https" or not host.endswith((".qq.com", ".gtimg.cn", ".gtimg.com", ".qqmusic.com")):
        raise PublicError("QQ 音乐返回了无法识别的播放地址")
    return uri


async def run(request):
    from qqmusic_api import Client, Credential

    credential = Credential.model_validate(request["credential"]) if request.get("credential") else None
    async with Client(credential=credential, device_path=request["device"]) as client:
        op = request["op"]
        if op == "login":
            return await login(client, request["method"])
        if not credential or not credential.is_valid():
            raise PublicError("请先扫码登录 QQ 音乐")
        if op == "lists":
            return await playlists(client, credential)
        if op == "fetch":
            return await fetch(client, int(request["id"]))
        if op == "stream":
            return await stream(client, request["mid"])
        raise PublicError("未知的账号操作")


def main():
    try:
        from importlib.metadata import version
        if version("qqmusic-api-python") != "0.9.0":
            raise ImportError()
        from qqmusic_api import CredentialExpiredError, CredentialInvalidError, LoginAuthExpiredError
    except ImportError:
        send(error="扫码组件未安装或版本不匹配，请重新运行项目安装脚本")
        return
    try:
        request = json.load(sys.stdin)
        send(value=asyncio.run(run(request)))
    except (CredentialExpiredError, CredentialInvalidError, LoginAuthExpiredError):
        send(error="QQ 音乐授权已过期，请用 -login 重新扫码", expired=True)
    except asyncio.TimeoutError:
        send(error="连接 QQ 音乐超时，请检查网络后重试")
    except PublicError as exc:
        send(error=str(exc))
    except Exception as exc:
        # SDK exception messages can contain URLs, cookies, or entire request bodies.
        code = getattr(exc, "code", None)
        suffix = f"（服务代码 {code}）" if isinstance(code, int) else ""
        send(error="QQ 音乐请求失败 " + type(exc).__name__ + suffix)


if __name__ == "__main__":
    main()
