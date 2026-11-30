"""Exercise the multi-request protocol with one authenticated SDK client."""

import io
import json
import unittest
from unittest.mock import AsyncMock, MagicMock, call, patch

import bridge


class StreamWorkerTests(unittest.IsolatedAsyncioTestCase):
    async def test_child_reuses_client_after_song_denial_and_closes_on_eof(self):
        requests = [
            {"mid": "a", "media_mid": "m1", "song_type": 2, "device": "device.json",
             "credential": {"musicid": 123, "musickey": "test"}},
            {"mid": "blocked"},
            {"mid": "b", "media_mid": "m3"},
        ]
        lines = io.StringIO("".join(json.dumps(item) + "\n" for item in requests))
        connection = MagicMock()
        client = connection.__aenter__.return_value
        resolve = AsyncMock(side_effect=["url-a", bridge.PublicError("此歌曲不可播放"), "url-b"])
        with patch("qqmusic_api.Client", return_value=connection) as make_client, \
             patch.object(bridge.sys, "stdin", lines), \
             patch.object(bridge, "stream", resolve), patch.object(bridge, "send") as send:
            await bridge.serve_streams()

        make_client.assert_called_once()
        self.assertEqual(123, make_client.call_args.kwargs["credential"].musicid)
        self.assertEqual("device.json", make_client.call_args.kwargs["device_path"])
        self.assertEqual(resolve.await_args_list, [
            call(client, "a", "m1", 2), call(client, "blocked", None, 0), call(client, "b", "m3", 0)
        ])
        self.assertEqual(send.call_args_list, [
            call(value="url-a"), call(error="此歌曲不可播放"), call(value="url-b")
        ])
        connection.__aexit__.assert_awaited_once()
