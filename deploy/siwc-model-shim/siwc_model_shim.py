#!/usr/bin/env python3
"""Compatibility shim in front of an east SIWC group.

- GET /v1/models            -> local OpenAI-compatible catalog
- POST /v1/chat/completions -> translated to POST /v1/responses and converted back
- everything else           -> streamed through to 127.0.0.1:4947 unchanged
"""
import json
import logging
import os
import time
import uuid
from http.client import HTTPConnection, HTTPException, IncompleteRead
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

UPSTREAM = ('127.0.0.1', 4947)
CONNECT_TIMEOUT = 10
UPSTREAM_TIMEOUT = 600  # Inactivity, not a deadline on long generations.
DOWNSTREAM_TIMEOUT = 600
KEEPALIVE_TIMEOUT = 90
MODELS = json.loads(Path('/root/siwc-auto/siwc_models.json').read_text())
HOP = {'connection', 'keep-alive', 'proxy-authenticate', 'proxy-authorization',
       'te', 'trailers', 'transfer-encoding', 'upgrade', 'host', 'content-length'}


def model_obj(slug):
    return {'id': slug, 'object': 'model', 'created': 0, 'owned_by': 'openai'}


def incomplete_reason(event):
    data = event.get('response') or {}
    if isinstance(data, dict):
        details = data.get('incomplete_details') or {}
        if isinstance(details, dict):
            if details.get('reason') == 'max_output_tokens':
                return 'length'
            if details.get('reason') == 'content_filter':
                return 'content_filter'
    raise HTTPException('unrecognized incomplete response')


def sse_data(resp):
    completed = False
    for raw in resp:
        line = raw.decode('utf-8', 'replace').strip()
        if not line.startswith('data:'):
            continue
        payload = line[5:].strip()
        if not payload or payload == '[DONE]':
            continue
        try:
            event = json.loads(payload)
        except ValueError:
            raise HTTPException('invalid upstream event') from None
        if not isinstance(event, dict):
            raise HTTPException('invalid upstream event')
        kind = event.get('type')
        if kind in ('response.failed', 'response.cancelled', 'error') or event.get('error'):
            raise HTTPException('upstream stream failed')
        if kind == 'response.output_text.delta' and not isinstance(event.get('delta', ''), str):
            raise HTTPException('invalid delta')
        if kind == 'response.completed':
            result = event.get('response') or {}
            if not isinstance(result, dict) or result.get('error') or result.get('status') in ('failed', 'cancelled'):
                raise HTTPException('failed response')
            if result.get('status') == 'incomplete':
                event['type'] = 'response.incomplete'
        if kind in ('response.completed', 'response.incomplete'):
            completed = True
        yield event
    if not completed or resp.length:
        raise HTTPException('missing upstream completion')


class Handler(BaseHTTPRequestHandler):
    protocol_version = 'HTTP/1.1'
    disable_nagle_algorithm = True

    def handle_one_request(self):
        self._started = False
        self._stage = 'client_read'
        self.connection.settimeout(getattr(self.server, 'idle_timeout', KEEPALIVE_TIMEOUT))
        return super().handle_one_request()

    def end_headers(self):
        if not getattr(self, '_sending_continue', False):
            self._started = True
        super().end_headers()

    def handle_expect_100(self):
        self._sending_continue = True
        try:
            return super().handle_expect_100()
        finally:
            self._sending_continue = False

    def _guard(self, fn):
        self.connection.settimeout(DOWNSTREAM_TIMEOUT)
        try:
            return fn()
        except (OSError, HTTPException) as exc:
            self.close_connection = True
            timeout = isinstance(exc, TimeoutError)
            if self._stage == 'client_read':
                code = 408 if timeout else 400
            else:
                code = 504 if timeout else 502
            # A response already in flight must end with a transport error.
            # Never append JSON, a zero chunk, a replay or a fake [DONE].
            logging.warning('shim_io stage=%s cause=%s started=%d',
                            self._stage, type(exc).__name__, self._started)
            if not self._started:
                self._headers_buffer = []
                msg = {400:'Incomplete request', 408:'Request timed out',
                       502:'Upstream connection failed', 504:'Upstream timed out'}[code]
                try:
                    self._json(code, {'error': {'message': msg, 'type': 'gateway_error'}})
                except OSError:
                    pass

    def _request_body(self):
        try:
            length = int(self.headers.get('Content-Length') or 0)
        except ValueError:
            raise HTTPException('invalid length') from None
        if length < 0 or length > (1 << 63) - 1:
            raise HTTPException('invalid length')
        if not length:
            return None
        body = self.rfile.read(length)
        if len(body) != length:
            raise IncompleteRead(body, length - len(body))
        return body

    def _connect(self, conn):
        self._stage = 'upstream_connect'
        conn.connect()
        conn.sock.settimeout(UPSTREAM_TIMEOUT)
        self._stage = 'upstream_headers'

    def log_message(self, fmt, *args):
        pass

    def _json(self, code, payload):
        body = json.dumps(payload).encode()
        self._stage = 'client_write'
        self.send_response(code)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def _models(self):
        self._json(200, {'object': 'list', 'data': [model_obj(s) for s in MODELS]})

    def _headers(self):
        return {k: v for k, v in self.headers.items() if k.lower() not in HOP}

    def _proxy(self):
        body = self._request_body()
        headers = self._headers()
        conn = HTTPConnection(*UPSTREAM, timeout=CONNECT_TIMEOUT)
        try:
            self._connect(conn)
            conn.request(self.command, self.path, body=body, headers=headers)
            with conn.getresponse() as resp:
                self._relay(resp)
        finally:
            conn.close()

    def _relay(self, resp):
        media = (resp.getheader('Content-Type') or '').partition(';')[0].strip().lower()
        sse = 200 <= resp.status < 300 and media == 'text/event-stream'
        no_body = resp.status in (204, 304) or 100 <= resp.status < 200
        remaining = resp.length
        self._stage = 'client_write'
        self.send_response(resp.status)
        for k, v in resp.getheaders():
            if k.lower() not in ('connection', 'transfer-encoding', 'content-length', 'keep-alive'):
                self.send_header(k, v)
        if not no_body:
            if remaining is None:
                self.send_header('Transfer-Encoding', 'chunked')
            else:
                self.send_header('Content-Length', str(remaining))
        self.end_headers()
        if no_body:
            return
        chunked = remaining is None
        read = resp.read1 if sse else resp.read
        size = 8192 if sse or chunked else 65536
        while remaining is None or remaining > 0:
            self._stage = 'upstream_body'
            chunk = read(size if chunked else min(size, remaining))
            if not chunk:
                if remaining:
                    raise IncompleteRead(b'', remaining)
                break
            self._stage = 'client_write'
            if chunked:
                self.wfile.write(b'%x\r\n' % len(chunk) + chunk + b'\r\n')
            else:
                remaining -= len(chunk)
                self.wfile.write(chunk)
            self.wfile.flush()
        if chunked:
            self._stage = 'client_write'
            self.wfile.write(b'0\r\n\r\n')
            self.wfile.flush()

    def _chat(self):
        body = self._request_body()
        try:
            req = json.loads(body or b'{}')
            if not isinstance(req, dict):
                raise ValueError()
            messages = req.get('messages') or []
            if not isinstance(messages, list) or not all(isinstance(m, dict) for m in messages):
                raise ValueError()
        except ValueError:
            return self._json(400, {'error': {'message': 'invalid JSON body', 'type': 'invalid_request_error'}})
        model = req.get('model')
        upstream_body = {
            'model': model,
            'input': [{'role': m.get('role', 'user'), 'content': m.get('content', '')} for m in messages],
            'stream': True,
            'store': False,
        }
        for src, dst in (('max_tokens', 'max_output_tokens'), ('temperature', 'temperature'), ('top_p', 'top_p')):
            if req.get(src) is not None:
                upstream_body[dst] = req[src]
        headers = self._headers()
        headers['Content-Type'] = 'application/json'
        conn = HTTPConnection(*UPSTREAM, timeout=CONNECT_TIMEOUT)
        resp = None
        try:
            self._connect(conn)
            conn.request('POST', '/v1/responses', body=json.dumps(upstream_body).encode(), headers=headers)
            resp = conn.getresponse()
            self._stage = 'upstream_body'
            if resp.status != 200:
                payload = resp.read()
                self._stage = 'client_write'
                self.send_response(resp.status)
                self.send_header('Content-Type', resp.getheader('Content-Type') or 'application/json')
                self.send_header('Content-Length', str(len(payload)))
                self.end_headers()
                self.wfile.write(payload)
                return
            cid = 'chatcmpl-' + uuid.uuid4().hex
            created = int(time.time())
            finish = 'stop'
            if not req.get('stream'):
                text, usage = [], None
                for event in sse_data(resp):
                    t = event.get('type')
                    if t == 'response.output_text.delta':
                        text.append(event.get('delta', ''))
                    elif t in ('response.completed', 'response.incomplete'):
                        if t == 'response.incomplete':
                            finish = incomplete_reason(event)
                        usage = (event.get('response') or {}).get('usage')
                        if not isinstance(usage, dict):
                            usage = None
                out = {
                    'id': cid, 'object': 'chat.completion', 'created': created, 'model': model,
                    'choices': [{'index': 0, 'message': {'role': 'assistant', 'content': ''.join(text)},
                                 'finish_reason': finish}],
                }
                if usage:
                    out['usage'] = {'prompt_tokens': usage.get('input_tokens', 0),
                                    'completion_tokens': usage.get('output_tokens', 0),
                                    'total_tokens': usage.get('total_tokens', 0)}
                return self._json(200, out)

            self._stage = 'client_write'
            self.send_response(200)
            self.send_header('Content-Type', 'text/event-stream')
            self.send_header('Cache-Control', 'no-cache')
            self.send_header('Transfer-Encoding', 'chunked')
            self.end_headers()
            def emit(obj):
                self._stage = 'client_write'
                data = ('data: ' + json.dumps(obj) + '\n\n').encode()
                self.wfile.write(b'%x\r\n' % len(data) + data + b'\r\n')
                self.wfile.flush()
                self._stage = 'upstream_body'
            emit({'id': cid, 'object': 'chat.completion.chunk', 'created': created, 'model': model,
                  'choices': [{'index': 0, 'delta': {'role': 'assistant'}, 'finish_reason': None}]})
            for event in sse_data(resp):
                if event.get('type') == 'response.incomplete':
                    finish = incomplete_reason(event)
                if event.get('type') == 'response.output_text.delta' and event.get('delta'):
                    emit({'id': cid, 'object': 'chat.completion.chunk', 'created': created, 'model': model,
                          'choices': [{'index': 0, 'delta': {'content': event['delta']}, 'finish_reason': None}]})
            emit({'id': cid, 'object': 'chat.completion.chunk', 'created': created, 'model': model,
                  'choices': [{'index': 0, 'delta': {}, 'finish_reason': finish}]})
            self._stage = 'client_write'
            done = b'data: [DONE]\n\n'
            self.wfile.write(b'%x\r\n' % len(done) + done + b'\r\n')
            self.wfile.write(b'0\r\n\r\n')
            self.wfile.flush()
        finally:
            if resp is not None:
                resp.close()
            conn.close()

    def do_GET(self):
        return self._guard(self._get)

    def _get(self):
        path = self.path.split('?', 1)[0]
        if path == '/v1/models':
            return self._models()
        if path.startswith('/v1/models/'):
            slug = path[len('/v1/models/'):]
            if slug in MODELS:
                return self._json(200, model_obj(slug))
            return self._json(404, {'error': {'message': 'model not found', 'type': 'invalid_request_error'}})
        return self._proxy()

    def do_POST(self):
        if self.path.split('?', 1)[0] == '/v1/chat/completions':
            return self._guard(self._chat)
        return self._guard(self._proxy)

    def do_PUT(self):
        return self._guard(self._proxy)

    do_PATCH = do_PUT
    do_DELETE = do_PUT
    do_OPTIONS = do_PUT


class RelayServer(ThreadingHTTPServer):
    request_queue_size = 256


if __name__ == '__main__':
    # The short-lived rollout instance is loopback-only, like the primary.
    bridge = os.environ.get('SIWC_SHIM_ROLLOUT') == '1'
    with RelayServer(('127.0.0.1', 14948 if bridge else 4948), Handler) as server:
        server.idle_timeout = 10 if bridge else KEEPALIVE_TIMEOUT
        server.serve_forever()
