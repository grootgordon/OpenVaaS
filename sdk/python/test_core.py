"""Offline transport checks for the Python SDK."""

from io import BytesIO
import unittest
from unittest.mock import Mock, patch
from urllib.error import HTTPError
from urllib.parse import parse_qs

from openvaas import ApiError, MpsClient, VodClient


def response(body=b'{"RequestId": "example"}'):
    stream = BytesIO(body)
    stream.status = 200
    return stream


def failure(status):
    return HTTPError("https://test.invalid", status, "test", {}, BytesIO(b'{"RequestId": "request"}'))


class TransportTest(unittest.TestCase):
    def test_wire_fields(self):
        client = VodClient("test", "test")
        client._http.open = Mock(return_value=response())
        self.assertEqual(client.list_videos(PageSize=8)["RequestId"], "example")
        form = parse_qs(client._http.open.call_args[0][0].data.decode())
        self.assertEqual(form["PageSize"], ["8"])
        for params in ({"page_size": 2, "PageSize": 1}, {"page_siz": 8}, {"Signature": "override"}):
            with self.assertRaises(TypeError):
                client.list_videos(**params)
        self.assertEqual(client._http.open.call_count, 1)

    @patch("openvaas.core.time.sleep")
    def test_retry_scope(self, _):
        client = VodClient("test", "test")
        client._http.open = Mock(side_effect=[failure(503), response()])
        with self.assertRaises(ApiError) as error:
            client.create_upload_video(file_name="video.mp4")
        self.assertEqual(error.exception.request_id, "request")
        self.assertEqual(client._http.open.call_count, 1)

        for api, action, fields in (
            (client, "ListVideos", {}),
            (MpsClient("test", "test"), "SubmitJobs", {"ClientRequestId": "same-job"}),
        ):
            api._http.open = Mock(side_effect=[failure(503), response()])
            api.call(action, fields)
            requests = [parse_qs(c[0][0].data.decode()) for c in api._http.open.call_args_list]
            self.assertEqual(len(requests), 2)
            self.assertNotEqual(requests[0]["SignatureNonce"], requests[1]["SignatureNonce"])
            self.assertNotEqual(requests[0]["Signature"], requests[1]["Signature"])

    def test_unexpected_response(self):
        for raw in (b"[]", b"", b"upstream error"):
            client = VodClient("test", "test")
            client._http.open = Mock(return_value=response(raw))
            with self.assertRaises(ApiError) as error:
                client.get_vod_overview()
            self.assertEqual(error.exception.code, "InvalidResponse")


if __name__ == "__main__":
    unittest.main()
