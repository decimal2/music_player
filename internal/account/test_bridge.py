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
            song = SimpleNamespace(mid="mid", title="title", id=12, type=0, singer=[])
            for more in (1, 0):
                yield SimpleNamespace(info=SimpleNamespace(id=42, title="list"), total=2, songs=[song],
                                      hasmore=more, code=0, subcode=0)
        get = Mock(return_value=SimpleNamespace(paginate=pages))
        result = await bridge.fetch(SimpleNamespace(songlist=SimpleNamespace(get_detail=get)), 42)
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

    async def test_sdk_paging_contract(self):
        async with Client() as client:
            self.assertTrue(callable(client.user.get_fav_songlist("example").iter_items))
            self.assertTrue(callable(client.songlist.get_detail(42).paginate))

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
        self.assertEqual("https://isure.stream.qqmusic.qq.com/file.mp3?vkey=example",
                         await bridge.stream(SimpleNamespace(song=song), "song"))
