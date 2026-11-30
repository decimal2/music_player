"""Private stdin/stdout protocol used by the Go player and its installed venv."""
import asyncio
import base64
import html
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


class LoginRequired(PublicError):
    """The displayed account needs a fresh QR session."""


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


def track_row(song):
    if not song.mid or not (song.title or song.name):
        raise PublicError("曲目信息不完整")
    artists = [{"Name": name, "MID": getattr(singer, "mid", "") or ""} for singer in song.singer
               if (name := (singer.name or "").strip())]
    return {"MID": song.mid, "ID": song.id if song.type == 0 else 0,
            "Title": song.title or song.name, "MediaMID": song.file.media_mid, "SongType": song.type,
            "Artist": " / ".join(artist["Name"] for artist in artists), "Artists": artists}


async def fetch(client, playlist_id, preview=False):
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
        start = len(tracks)
        tracks.extend(track_row(song) for song in page.songs)
        if page.hasmore and len(tracks) >= expected:
            raise PublicError("歌单分页信息不一致")
        if preview and page.hasmore:
            send(page={"ID": playlist_id, "Name": name, "Tracks": tracks[start:]}, total=expected)
        if not page.hasmore:
            if len(tracks) != expected:
                raise PublicError("歌单返回的曲目数与总数不一致")
            return {"ID": playlist_id, "Name": name, "Tracks": tracks}
    raise PublicError("歌单分页未完成")


CATALOG_SIZE = 20


def catalog_entry(kind, identifier, name, detail=""):
    return {"Kind": kind, "ID": str(identifier), "Name": html.unescape(name),
            "Detail": html.unescape(detail or "")}


async def search_catalog(client, kind, query, page):
    from qqmusic_api.modules.search import SearchType

    search_type = {"playlists": SearchType.SONGLIST, "albums": SearchType.ALBUM, "users": SearchType.USER}[kind]
    result = await client.search.search_by_type(query, search_type, num=CATALOG_SIZE, page=page, highlight=False)
    if kind == "playlists":
        rows = result.songlist
        entries = [catalog_entry(kind, p.id, p.title, p.nickname) for p in rows if p.id > 0 and p.title]
    elif kind == "albums":
        rows = result.album
        entries = [catalog_entry(kind, a.mid, a.title or a.name, a.singer) for a in rows if a.mid and (a.title or a.name)]
    else:
        rows = result.user
        entries = []
        for user in rows:
            uid = user.get("encrypt_uin") or user.get("uin")
            name = user.get("title") or user.get("nickname")
            if uid and name:
                entries.append(catalog_entry(kind, uid, name, user.get("identify_title")))
    return {"Entries": entries, "More": bool(rows) and result.nextpage != -1}


async def user_playlists(client, uid, page):
    from qqmusic_api.core import CgiRequest

    if uid.isdecimal():
        # Older search rows can contain only the numeric account identifier.
        result = await client.user.get_created_songlist(int(uid))
        choices = [catalog_entry("playlists", p.id, p.title) for p in result.playlists
                   if p.id > 0 and p.title and not p.invalid]
        if not result.finished and len(result.playlists) < result.total:
            raise PublicError("QQ 音乐未返回完整的用户歌单")
        start = (page - 1) * CATALOG_SIZE
        return {"Entries": choices[start:start + CATALOG_SIZE], "More": start + CATALOG_SIZE < len(choices)}
    # The SDK's get_homepage only requests the profile header. Fetch the
    # public disc tab using the same authenticated SDK client and endpoint.
    result = await CgiRequest(_executor=client, module="music.UnifiedHomepage.UnifiedHomepageSrv",
                              method="GetHomepageTabDetail", require_login=True,
                              param={"uin": uid, "IsQueryTabDetail": 1, "TabID": "disc",
                                     "PageNum": page - 1, "PageSize": CATALOG_SIZE, "Order": 0})
    tab = result.get("DiscTab") or {}
    rows = tab.get("List") or []
    entries = [catalog_entry("playlists", row["Dissid"], row["Title"], row.get("Subtitle"))
               for row in rows if str(row.get("Dissid", "")).isdecimal() and int(row["Dissid"]) > 0 and row.get("Title")]
    more = tab.get("HasMore", len(rows) >= CATALOG_SIZE)
    return {"Entries": entries, "More": bool(rows) and more in (True, "1")}


async def open_catalog(client, kind, identifier, page):
    if kind == "users":
        return await user_playlists(client, identifier, page)
    if kind == "albums":
        result = await client.album.get_song(identifier, num=CATALOG_SIZE, page=page)
        if result.album_mid != identifier:
            raise PublicError("QQ 音乐返回的专辑编号不匹配")
        songs = result.song_list
        more = (page - 1) * CATALOG_SIZE + len(songs) < result.total_num
    elif kind == "artists":
        result = await client.singer.get_songs_list(identifier, num=CATALOG_SIZE, page=page)
        if result.singer_mid and result.singer_mid != identifier:
            raise PublicError("QQ 音乐返回的歌手编号不匹配")
        songs = result.song_list
        more = (page - 1) * CATALOG_SIZE + len(songs) < result.total_num
    else:
        pid = int(identifier)
        result = await client.songlist.get_detail(pid, num=CATALOG_SIZE, page=page)
        if result.code or result.subcode or result.info.id != pid:
            raise PublicError("无法打开此歌单，或 QQ 音乐返回的编号不匹配")
        songs, more = result.songs, bool(result.hasmore)
    if more and not songs:
        raise PublicError("QQ 音乐返回了不完整的曲目页")
    return {"Tracks": [track_row(song) for song in songs], "More": more}


async def stream(client, mid, media_mid=None, song_type=0):
    from qqmusic_api.core.exceptions import NetworkError
    from qqmusic_api.modules.song import SongFileInfo, SongFileType

    if not media_mid:
        # Snapshots from earlier versions and some catalog entries lack file metadata.
        track = (await client.song.get_detail(mid)).track
        if track.mid != mid:
            raise PublicError("歌曲编号不匹配")
        song_type, media_mid = track.type, track.file.media_mid
    info = SongFileInfo(mid=mid, song_type=song_type, media_mid=media_mid or None)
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
        except (asyncio.TimeoutError, NetworkError):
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
            raise LoginRequired("请先扫码登录 QQ 音乐")
        if op == "lists":
            return await playlists(client, credential)
        if op == "fetch":
            return await fetch(client, int(request["id"]), request.get("preview", False))
        if op == "catalog_search":
            return await search_catalog(client, request["kind"], request["query"], request["page"])
        if op == "catalog_open":
            return await open_catalog(client, request["kind"], request["catalog_id"], request["page"])
        raise PublicError("未知的账号操作")


def public_error(exc):
    from qqmusic_api import CredentialExpiredError, CredentialInvalidError, LoginAuthExpiredError

    if isinstance(exc, (LoginRequired, CredentialExpiredError, CredentialInvalidError, LoginAuthExpiredError)):
        return {"error": "QQ 音乐授权已过期，请重新扫码", "expired": True}
    if isinstance(exc, asyncio.TimeoutError):
        return {"error": "连接 QQ 音乐超时，请检查网络后重试"}
    if isinstance(exc, PublicError):
        return {"error": str(exc)}
    # SDK exceptions can include URLs, cookies or entire request bodies.
    code = getattr(exc, "code", None)
    suffix = f"（服务代码 {code}）" if isinstance(code, int) else ""
    return {"error": "QQ 音乐请求失败 " + type(exc).__name__ + suffix}


async def serve_streams():
    from qqmusic_api import Client, Credential

    first = sys.stdin.readline()
    if not first:
        return
    request = json.loads(first)
    credential = Credential.model_validate(request["credential"])
    if not credential.is_valid():
        raise LoginRequired("请先扫码登录 QQ 音乐")
    async with Client(credential=credential, device_path=request["device"]) as client:
        while True:
            try:
                url = await stream(client, request["mid"], request.get("media_mid"), request.get("song_type", 0))
                send(value=url)
            except Exception as exc:
                send(**public_error(exc))
            # Go serializes requests. At this boundary the preceding request
            # has finished, and a blocking read wakes on the next line or EOF.
            line = sys.stdin.readline()
            if not line:
                return
            request = json.loads(line)


def main():
    try:
        from importlib.metadata import version
        if version("qqmusic-api-python") != "0.9.0":
            raise ImportError()
        from qqmusic_api import Client
    except ImportError:
        send(error="扫码组件未安装或版本不匹配，请完整解压安装包或运行源码安装脚本")
        return
    try:
        if sys.argv[1:] == ["stream-worker"]:
            asyncio.run(serve_streams())
        else:
            request = json.load(sys.stdin)
            send(value=asyncio.run(run(request)))
    except Exception as exc:
        send(**public_error(exc))


if __name__ == "__main__":
    main()
