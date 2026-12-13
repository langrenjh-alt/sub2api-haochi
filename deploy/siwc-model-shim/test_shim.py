"""Run: python3 -B test_shim.py [path/to/siwc_model_shim.py] [-v]

No live traffic. Two loopback servers on kernel-assigned ports, synthetic
catalog and messages. The first-delta checks use a latch, not a speed cutoff.
"""
import http.client as http
import importlib.util
import json
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
import socket
import struct
import sys
import threading
import time
import unittest
from unittest.mock import patch

sys.dont_write_bytecode = True
TARGET = Path(__file__).with_name("siwc_model_shim.py")
if __name__ == "__main__" and len(sys.argv) > 1 and sys.argv[1].endswith(".py"):
    TARGET = Path(sys.argv.pop(1))
SSE = "Text/Event-Stream; charset=UTF-8"
DELTA = 'data: {"type":"response.output_text.delta","delta":"你好"}\n\n'.encode()
FIRST = b': ping\n\ndata: {"type":"response.created"}\n\n' + DELTA
DONE = (b'data: {"type":"response.completed","response":{"usage":'
        b'{"input_tokens":2,"output_tokens":1,"total_tokens":3}}}\n\n')
JSON = b'{"model":"test","input":"ok","stream":true}'


def load_shim():
    spec = importlib.util.spec_from_file_location("shim_under_test", TARGET)
    mod = importlib.util.module_from_spec(spec)
    # Never load a deployment's actual model catalog.
    with patch.object(Path, "read_text", return_value='["test"]'):
        spec.loader.exec_module(mod)
    return mod


class LocalServer(ThreadingHTTPServer):
    def __init__(self, handler):
        self.errors = []
        super().__init__(("127.0.0.1", 0), handler)
        self.thread = threading.Thread(target=self.serve_forever, args=(0.02,), daemon=True)
        self.thread.start()

    def handle_error(self, request, client_address):
        self.errors.append(type(sys.exc_info()[1]).__name__)

    def stop(self):
        self.shutdown()
        self.server_close()
        self.thread.join(1)


class Fake(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *args):
        pass

    def headers_out(self, size=None, kind=SSE, status=200):
        self.send_response(status)
        self.send_header("cOnTeNt-TyPe", kind)
        self.send_header("X-Test", "preserved")
        if size is None:
            self.send_header("Transfer-Encoding", "chunked")
        elif size == "eof":
            self.send_header("Connection", "close")
        else:
            self.send_header("Content-Length", str(size))
        self.end_headers()

    def chunk(self, payload):
        self.wfile.write(b"%x\r\n" % len(payload) + payload + b"\r\n")

    def do_POST(self):
        self.close_connection = True
        test = self.server.case
        req = self.rfile.read(int(self.headers.get("Content-Length", "0")))
        test.calls.append((self.path, req))
        try:
            test.serve(self)
        except (ConnectionError, OSError):
            test.upstream_closed.set()


class ShimTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.shim = load_shim()

    def setUp(self):
        self.calls = []
        self.release = threading.Event()
        self.upstream_closed = threading.Event()
        self.handler_done = threading.Event()
        self.slow = False
        self.timeout = 3
        self.upstream = LocalServer(Fake)
        self.upstream.case = self
        self.addCleanup(self.upstream.stop)
        addr = self.upstream.server_address
        case = self

        class OnlyLocal(http.HTTPConnection):
            def __init__(self, host, port=None, **kwargs):
                if (host, port) != addr:
                    raise AssertionError("Unexpected upstream address")
                # Keep earlier 600s baseline builds from blocking the suite.
                kwargs["timeout"] = min(kwargs.get("timeout", case.timeout), case.timeout)
                super().__init__(host, port, **kwargs)

        class Handler(self.shim.Handler):
            def finish(self):
                try:
                    super().finish()
                finally:
                    case.handler_done.set()

        self.shim.HTTPConnection = OnlyLocal
        self.shim.UPSTREAM = addr
        self.proxy = LocalServer(Handler)
        self.addCleanup(self.proxy.stop)
        self.client = http.HTTPConnection(*self.proxy.server_address, timeout=4)
        self.addCleanup(self.client.close)
        self.addCleanup(self.release.set)

    def request(self, body=JSON, path="/v1/responses", abort=False):
        self.shim.UPSTREAM_TIMEOUT = self.timeout
        self.shim.CONNECT_TIMEOUT = self.timeout
        self.client.request("GET" if body is None else "POST", path, body,
                            {"Content-Type": "application/json", "Connection": "close"})
        if abort:
            fmt = "HH" if sys.platform == "win32" else "ii"
            self.client.sock.setsockopt(socket.SOL_SOCKET, socket.SO_LINGER, struct.pack(fmt, 1, 0))
        resp = self.client.getresponse()
        self.addCleanup(resp.close)
        self.assertFalse(resp.getheader("Transfer-Encoding") and resp.getheader("Content-Length"))
        return resp

    def early(self, mode):
        tail = b': ' + b'x' * 16900 + b'\n\n' + DELTA
        full = FIRST + tail

        def serve(h):
            if mode == "chunked":
                h.headers_out()
                split = FIRST.index("你".encode()) + 1
                h.chunk(FIRST[:split])
                h.chunk(FIRST[split:])
            elif mode == "partial":
                h.headers_out()
                h.wfile.write(b"%x\r\n" % len(full) + FIRST)
            else:
                h.headers_out(len(full) if mode == "fixed" else "eof")
                h.wfile.write(FIRST)
            # No more data until the downstream reads the first entire delta.
            self.slow = not self.release.wait(1.2)
            if mode == "chunked":
                h.chunk(tail)
                h.chunk(b"")
            elif mode == "partial":
                h.wfile.write(tail + b"\r\n0\r\n\r\n")
            else:
                h.wfile.write(tail)

        self.serve = serve
        resp = self.request()
        self.assertEqual(resp.status, 200)
        self.assertEqual(resp.getheader("X-Test"), "preserved")
        prefix = resp.read(len(FIRST))
        self.release.set()
        self.assertEqual(prefix, FIRST)
        self.assertEqual(prefix + resp.read(), full)
        self.assertFalse(self.slow, "First complete text delta was buffered")
        self.assertEqual(self.calls, [("/v1/responses", JSON)])

    def test_chunked_utf8(self):
        self.early("chunked")

    def test_partial_chunk(self):
        self.early("partial")

    def test_content_length_sse(self):
        self.early("fixed")

    def test_close_delimited(self):
        self.early("eof")

    def test_small_events_do_not_trigger_whole_request_timeout(self):
        self.timeout = 0.5
        pieces = [FIRST, DELTA, DELTA, DELTA, DONE, b"data: [DONE]\n\n"]
        def serve(h):
            h.headers_out()
            for part in pieces:
                h.chunk(part)
                time.sleep(0.125)
            h.chunk(b"")
        self.serve = serve
        resp = self.request()
        self.assertEqual(resp.status, 200)
        self.assertEqual(resp.read(), b"".join(pieces))

    def test_empty_response(self):
        self.serve = lambda h: h.headers_out(0, "application/json", 204)
        resp = self.request()
        self.assertEqual((resp.status, resp.read()), (204, b""))
        self.assertIsNone(resp.getheader("Transfer-Encoding"))

    def test_keepalive_resets_response_state(self):
        # After a successful response on this connection, a new request that
        # failed before headers still needs a correctly framed gateway error.
        def serve(h):
            if len(self.calls) == 1:
                h.headers_out()
                h.chunk(FIRST)
                h.chunk(b"")
        self.serve = serve
        self.shim.UPSTREAM_TIMEOUT = self.timeout
        self.client.request("POST", "/v1/responses", JSON)
        original_socket = self.client.sock
        with self.client.getresponse() as resp:
            self.assertEqual((resp.status, resp.read()), (200, FIRST))
        self.assertIs(self.client.sock, original_socket)
        resp = self.request()
        self.assertEqual(resp.status, 502)
        self.assertIn("error", json.loads(resp.read()))
        self.assertEqual(len(self.calls), 2)

    def test_incoming_body_interrupted(self):
        self.serve = lambda h: h.headers_out(0, "application/json", 200)
        self.client.request("POST", "/v1/responses", JSON,
                            {"Content-Length": str(len(JSON) + 5), "Connection": "close"})
        self.client.sock.shutdown(socket.SHUT_WR)
        with self.client.getresponse() as resp:
            self.assertEqual(resp.status, 400)
            self.assertIn("error", json.loads(resp.read()))
        self.assertFalse(self.calls)

    def test_json(self):
        body = b'{"text":"' + b'a' * 71000 + b'"}'
        def serve(h):
            h.headers_out(len(body), "application/json")
            h.wfile.write(body)
        self.serve = serve
        resp = self.request(path="/v1/responses?test=true")
        self.assertEqual((resp.status, resp.read()), (200, body))
        self.assertEqual(self.calls, [("/v1/responses?test=true", JSON)])

    def test_chunked_error(self):
        body = b'{"error":"synthetic rate limit"}'
        def serve(h):
            h.headers_out(None, "application/json", 429)
            h.chunk(body)
            h.chunk(b"")
        self.serve = serve
        resp = self.request()
        self.assertEqual((resp.status, resp.read()), (429, body))
        self.assertEqual(len(self.calls), 1)

    def test_local_catalog(self):
        resp = self.request(None, "/v1/models")
        self.assertEqual(json.loads(resp.read())["data"][0]["id"], "test")
        self.assertFalse(self.calls)

    def short(self, mode):
        def serve(h):
            if mode == "fixed":
                h.headers_out(len(FIRST) + 10)
                h.wfile.write(FIRST)
            else:
                h.headers_out()
                h.chunk(FIRST)
                if mode == "timeout":
                    self.release.wait(2)
                else:
                    h.wfile.write(b"100\r\nbroken")
        self.timeout = 0.35 if mode == "timeout" else 3
        self.serve = serve
        resp = self.request()
        self.assertEqual(resp.status, 200)
        with self.assertRaises(http.IncompleteRead) as caught:
            resp.read()
        self.assertTrue(caught.exception.partial.startswith(FIRST))
        self.assertNotIn(b"[DONE]", caught.exception.partial)
        self.assertEqual(len(self.calls), 1)
        self.assertTrue(self.handler_done.wait(1))
        self.assertFalse(self.proxy.errors)

    def test_truncated_chunk(self):
        self.short("chunk")

    def test_truncated_fixed(self):
        self.short("fixed")

    def test_midstream_timeout(self):
        self.short("timeout")

    def test_header_timeout(self):
        self.timeout = 0.35
        self.serve = lambda h: self.release.wait(2)
        resp = self.request()
        self.assertEqual(resp.status, 504)
        self.assertIn("error", json.loads(resp.read()))
        self.assertEqual(len(self.calls), 1)

    def test_downstream_abort(self):
        def serve(h):
            h.headers_out()
            if self.release.wait(2):
                for _ in range(160):
                    h.chunk(b": " + b"x" * 8200 + b"\n\n")
                    time.sleep(0.01)
        self.serve = serve
        resp = self.request(abort=True)
        resp.close()
        self.client.close()
        self.release.set()
        self.assertTrue(self.upstream_closed.wait(2), "Upstream socket leaked")
        self.assertTrue(self.handler_done.wait(1))
        self.assertEqual(len(self.calls), 1)

    def chat(self, stream, completed, terminal=None, finish="stop"):
        def serve(h):
            h.headers_out()
            h.chunk(FIRST)
            if terminal is not None:
                h.chunk(terminal)
            elif completed:
                h.chunk(DONE)
            h.chunk(b"")
        self.serve = serve
        req = {"model": "test", "messages": [{"role": "user", "content": "ok"}],
               "stream": stream, "max_tokens": 8}
        resp = self.request(json.dumps(req).encode(), "/v1/chat/completions")
        self.assertEqual(len(self.calls), 1)
        self.assertEqual(self.calls[0][0], "/v1/responses")
        self.assertEqual(json.loads(self.calls[0][1])["max_output_tokens"], 8)
        if stream:
            self.assertEqual(resp.status, 200)
            try:
                data = resp.read()
            except http.IncompleteRead as exc:
                if completed:
                    raise
                data = exc.partial
            if not completed:
                self.assertNotIn(b"[DONE]", data)
                self.assertNotIn(b'"stop"', data)
                return
            events = [x[6:] for x in data.splitlines() if x.startswith(b"data: ")]
            self.assertEqual(events[-1], b"[DONE]")
            chunks = [json.loads(x)["choices"][0] for x in events[:-1]]
            self.assertEqual(chunks[-1]["finish_reason"], finish)
            self.assertEqual("".join(c["delta"].get("content", "") for c in chunks), "你好")
        elif completed:
            self.assertEqual(resp.status, 200)
            data = json.loads(resp.read())
            self.assertEqual(data["choices"][0]["message"]["content"], "你好")
            self.assertEqual(data["choices"][0]["finish_reason"], finish)
            if terminal is None:
                self.assertEqual(data["usage"]["total_tokens"], 3)
        else:
            self.assertIn(resp.status, (502, 504))
            resp.read()

    def test_chat_sync(self):
        self.chat(False, True)

    def test_chat_stream(self):
        self.chat(True, True)

    def test_chat_sync_incomplete(self):
        self.chat(False, False)

    def test_chat_stream_incomplete(self):
        self.chat(True, False)

    def test_chat_sync_limit(self):
        self.chat(False, True, b'data: {"type":"response.incomplete","response":'
                  b'{"incomplete_details":{"reason":"max_output_tokens"}}}\n\n', "length")

    def test_chat_stream_limit(self):
        self.chat(True, True, b'data: {"type":"response.incomplete","response":'
                  b'{"incomplete_details":{"reason":"max_output_tokens"}}}\n\n', "length")

    def test_chat_stream_failure(self):
        self.chat(True, False, b'data: {"type":"response.failed"}\n\ndata: [DONE]\n\n')

    def test_chat_content_filter(self):
        self.chat(True, True, b'data: {"type":"response.incomplete","response":'
                  b'{"incomplete_details":{"reason":"content_filter"}}}\n\n', "content_filter")

    def test_chat_unknown_incomplete(self):
        self.chat(False, False, b'data: {"type":"response.incomplete","response":{}}\n\n')

    def test_chat_failed_status(self):
        self.chat(False, False, b'data: {"type":"response.completed",'
                  b'"response":{"status":"failed"}}\n\n')

    def test_chat_malformed_event(self):
        self.chat(False, False, b"data: invalid\n\n" + DONE)

    def test_chat_bad_json(self):
        resp = self.request(b"{", "/v1/chat/completions")
        self.assertEqual(resp.status, 400)
        self.assertIn("error", json.loads(resp.read()))
        self.assertFalse(self.calls)


if __name__ == "__main__":
    unittest.main()
