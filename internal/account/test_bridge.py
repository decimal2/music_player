"""Contract checks for the pinned QQMusicApi integration (run inside the install venv)."""
import asyncio
import unittest
from types import SimpleNamespace
from unittest.mock import AsyncMock, Mock, patch

import bridge
from qqmusic_api import Client, Credential
from qqmusic_api.models.login import QRCodeLoginEvents, QRLoginResult


class AccountBridgeTests(unittest.IsolatedAsyncioTestCase):
    async def test_qr_is_issued_before_success(self):
        credential = Credential(musicid=123, musickey="example")
        api = SimpleNamespace(get_qrcode=AsyncMock(return_value=SimpleNamespace(data=b"png")),
                              check_qrcode=AsyncMock(return_value=QRLoginResult(QRCodeLoginEvents.DONE, credential)))
        with patch.object(bridge, "send") as event:
            result = await bridge.login(SimpleNamespace(login=api), "qq")
        event.assert_called_once_with(qr="cG5n")
        self.assertEqual(123, result["musicid"])

    async def test_denial_never_creates_a_session(self):
        api = SimpleNamespace(get_qrcode=AsyncMock(return_value=SimpleNamespace(data=b"png")),
                              check_qrcode=AsyncMock(return_value=QRLoginResult(QRCodeLoginEvents.REFUSE)))
        with patch.object(bridge, "send"), self.assertRaisesRegex(bridge.PublicError, "取消"):
            await bridge.login(SimpleNamespace(login=api), "qq")

    async def test_paged_playlist(self):
        async def pages():
            song = SimpleNamespace(mid="mid", title="title", id=12, type=0, file=SimpleNamespace(media_mid="file-mid"), singer=[])
            for more in (1, 0):
                yield SimpleNamespace(info=SimpleNamespace(id=42, title="list"), total=2, songs=[song],
                                      hasmore=more, code=0, subcode=0)
        get = Mock(return_value=SimpleNamespace(paginate=pages))
        with patch.object(bridge, "send") as progress:
            result = await bridge.fetch(SimpleNamespace(songlist=SimpleNamespace(get_detail=get)), 42, preview=True)
        self.assertEqual(progress.call_count, 1)
        self.assertEqual(2, progress.call_args.kwargs["total"])
        self.assertEqual(["file-mid"], [t["MediaMID"] for t in progress.call_args.kwargs["page"]["Tracks"]])
        self.assertEqual([12, 12], [t["ID"] for t in result["Tracks"]])
        get.assert_called_once_with(42, num=100)

    async def test_stream_needs_account_entitlement(self):
        detail = SimpleNamespace(track=SimpleNamespace(mid="song", type=0,
                                 file=SimpleNamespace(media_mid="media")))
        row = SimpleNamespace(mid="song", result=104003, purl="")
        song = SimpleNamespace(get_detail=AsyncMock(return_value=detail),
                               get_song_urls=AsyncMock(return_value=SimpleNamespace(data=[row])),
                               get_cdn_dispatch=AsyncMock(return_value=SimpleNamespace(sip=["https://isure.stream.qqmusic.qq.com/"])))
        with self.assertRaisesRegex(bridge.PublicError, "104003"):
            await bridge.stream(SimpleNamespace(song=song), "song")
        song.get_cdn_dispatch.assert_not_awaited()
        row.result, row.purl = 0, "file.mp3?vkey=example"
        self.assertEqual("https://isure.stream.qqmusic.qq.com/file.mp3?vkey=example",
                         await bridge.stream(SimpleNamespace(song=song), "song"))

    async def test_playlist_metadata_skips_detail_and_still_requires_authorization(self):
        row = SimpleNamespace(mid="song", result=104003, purl="")
        song = SimpleNamespace(get_detail=AsyncMock(), get_song_urls=AsyncMock(return_value=SimpleNamespace(data=[row])))
        with self.assertRaisesRegex(bridge.PublicError, "104003"):
            await bridge.stream(SimpleNamespace(song=song), "song", "file-mid", 2)
        song.get_detail.assert_not_awaited()
        info = song.get_song_urls.await_args.args[0][0]
        self.assertEqual(("song", "file-mid", 2), (info.mid, info.media_mid, info.song_type))

    async def test_sdk_paging_contract(self):
        async with Client() as client:
            self.assertTrue(callable(client.user.get_fav_songlist("example").iter_items))
            self.assertTrue(callable(client.songlist.get_detail(42).paginate))

    async def test_catalog_uses_typed_search_and_provider_ids(self):
        from qqmusic_api.models.search import AlbumSearch, SongListSearch

        user = {"title": "小明", "uin": 123, "encrypt_uin": "enc123"}
        rows = SimpleNamespace(
            user=[user], nextpage=3,
            songlist=[SongListSearch.model_validate({"tid": "99", "dissname": "A &amp; B", "nickname": "作者"})],
            album=[AlbumSearch.model_construct(mid="album-mid", title="同名", singer="歌手")],
        )
        async with Client() as client:
            with patch.object(client, "execute", new_callable=AsyncMock) as execute:
                execute.return_value = rows
                for kind, number, identifier in (("albums", 2, "album-mid"), ("playlists", 3, "99"), ("users", 8, "enc123")):
                    result = await bridge.search_catalog(client, kind, "查询", 2)
                    request = execute.await_args.args[0]
                    self.assertEqual((number, 2, 20, False), (request.param["search_type"], request.param["page_num"],
                                     request.param["num_per_page"], request.param["highlight"]))
                    self.assertEqual(identifier, result["Entries"][0]["ID"])
                    self.assertTrue(result["More"])
                rows.nextpage = -1
                result = await bridge.search_catalog(client, "playlists", "查询", 3)
                self.assertEqual("A & B", result["Entries"][0]["Name"])
                self.assertFalse(result["More"])

    async def test_catalog_user_to_playlist_to_track(self):
        async with Client() as client:
            with patch.object(client, "execute", new_callable=AsyncMock) as execute:
                execute.return_value = {"DiscTab": {"List": [{"Dissid": 88, "Title": "公开歌单"}], "HasMore": "0"}}
                lists = await bridge.open_catalog(client, "users", "encrypted", 2)
                req = execute.await_args.args[0]
                self.assertTrue(req.require_login)
                self.assertEqual(("encrypted", 1), (req.param["uin"], req.param["PageNum"]))
                self.assertFalse(lists["More"])
                entry, = lists["Entries"]
                track = SimpleNamespace(mid="song-mid", id=5, type=0, title="标题",
                                        file=SimpleNamespace(media_mid="file-mid"), singer=[
                                            SimpleNamespace(name="三Z-STUDIO", mid="studio"),
                                            SimpleNamespace(name="A / B")])
                execute.return_value = SimpleNamespace(code=0, subcode=0, info=SimpleNamespace(id=88), songs=[track], hasmore=0)
                songs = await bridge.open_catalog(client, entry["Kind"], entry["ID"], 1)
                self.assertEqual(("song-mid", "file-mid"), (songs["Tracks"][0]["MID"], songs["Tracks"][0]["MediaMID"]))
                self.assertEqual([{"Name": "三Z-STUDIO", "MID": "studio"}, {"Name": "A / B", "MID": ""}],
                                 songs["Tracks"][0]["Artists"])
                self.assertEqual(88, execute.await_args.args[0].param["disstid"])
                execute.return_value.info.id = 9
                with self.assertRaises(bridge.PublicError):
                    await bridge.open_catalog(client, entry["Kind"], entry["ID"], 1)
                execute.return_value = SimpleNamespace(album_mid="album", total_num=21, song_list=[track])
                songs = await bridge.open_catalog(client, "albums", "album", 2)
                self.assertFalse(songs["More"])
                self.assertEqual(("album", 20), (execute.await_args.args[0].param["albumMid"],
                                                 execute.await_args.args[0].param["begin"]))
                with self.assertRaises(bridge.PublicError):
                    await bridge.open_catalog(client, "albums", "another", 2)

    async def test_artist_works_by_mid_and_page(self):
        track = SimpleNamespace(mid="song", id=7, type=0, title="Triple Threat",
                                file=SimpleNamespace(media_mid="audio"), singer=[])
        async with Client() as client:
            with patch.object(client, "execute", new_callable=AsyncMock) as execute:
                for page, more in ((1, True), (2, False)):
                    rows = [track] * (20 if more else 1)
                    execute.return_value = SimpleNamespace(singer_mid="selected-mid", total_num=21, song_list=rows)
                    result = await bridge.open_catalog(client, "artists", "selected-mid", page)
                    request = execute.await_args.args[0]
                    self.assertEqual("GetSingerSongList", request.method)
                    self.assertEqual(("selected-mid", 20, (page - 1) * 20),
                                     (request.param["singerMid"], request.param["number"], request.param["begin"]))
                    self.assertEqual(["song"] * len(rows), [t["MID"] for t in result["Tracks"]])
                    self.assertEqual(more, result["More"])
                execute.return_value = SimpleNamespace(singer_mid="selected-mid", total_num=0, song_list=[])
                self.assertEqual({"Tracks": [], "More": False},
                                 await bridge.open_catalog(client, "artists", "selected-mid", 1))
                execute.return_value.singer_mid = "other-mid"
                with self.assertRaisesRegex(bridge.PublicError, "歌手编号"):
                    await bridge.open_catalog(client, "artists", "selected-mid", 1)

    async def test_stream_bypasses_unneeded_cdn_dispatch(self):
        track = SimpleNamespace(mid="song", type=0, file=SimpleNamespace(media_mid="media"))
        row = SimpleNamespace(mid="song", result=0, purl="https://isure.stream.qqmusic.qq.com/example")
        song = SimpleNamespace(get_detail=AsyncMock(return_value=SimpleNamespace(track=track)),
                               get_song_urls=AsyncMock(return_value=SimpleNamespace(data=[row])),
                               get_cdn_dispatch=AsyncMock())
        self.assertEqual(row.purl, await bridge.stream(SimpleNamespace(song=song), "song"))
        song.get_cdn_dispatch.assert_not_awaited()

    async def test_stream_can_use_default_host_when_dispatch_times_out(self):
        track = SimpleNamespace(mid="song", type=0, file=SimpleNamespace(media_mid="media"))
        row = SimpleNamespace(mid="song", result=0, purl="file.mp3?vkey=example")
        song = SimpleNamespace(get_detail=AsyncMock(return_value=SimpleNamespace(track=track)),
                               get_song_urls=AsyncMock(return_value=SimpleNamespace(data=[row])),
                               get_cdn_dispatch=AsyncMock(side_effect=asyncio.TimeoutError))
        from qqmusic_api.core.exceptions import NetworkError
        for failure in (asyncio.TimeoutError(), NetworkError("offline")):
            song.get_cdn_dispatch.side_effect = failure
            self.assertEqual("https://isure.stream.qqmusic.qq.com/file.mp3?vkey=example",
                             await bridge.stream(SimpleNamespace(song=song), "song"))
