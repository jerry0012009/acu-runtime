"""Loopback-only Responses fixture for a disposable Windows desktop."""
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import sys
import time

marker, answer = sys.argv[1:]


class Chat(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_GET(self):
        if self.path != '/v1/models':
            self.send_error(404)
            return
        self.send_response(200)
        self.send_header('Content-Type', 'application/json')
        self.end_headers()
        self.wfile.write(b'{"data":[{"id":"gpt-6.3-astra"}]}')

    def do_POST(self):
        if self.path != '/v1/responses' or self.headers.get('Authorization') != 'Bearer isolated-fixture':
            self.send_error(404)
            return
        data = json.loads(self.rfile.read(int(self.headers['Content-Length'])))
        if data['model'] != 'gpt-6.3-astra' or marker not in json.dumps(data['input']):
            self.send_error(400)
            return
        print('received desktop marker on fixture model', flush=True)
        self.send_response(200)
        self.send_header('Content-Type', 'text/event-stream')
        self.end_headers()

        def emit(kind, **fields):
            event = json.dumps(dict(type=kind, **fields))
            self.wfile.write(f'event: {kind}\ndata: {event}\n\n'.encode())
            self.wfile.flush()

        reply = dict(id='resp_desktop', object='response', created_at=int(time.time()),
                     model=data['model'], status='in_progress', output=[])
        message = dict(id='msg_desktop', type='message', role='assistant', status='in_progress', content=[])
        emit('response.created', response=reply)
        emit('response.output_item.added', output_index=0, item=message)
        text = answer
        emit('response.output_text.delta', item_id=message['id'], output_index=0, content_index=0, delta=text)
        message.update(status='completed', content=[dict(type='output_text', text=text, annotations=[])])
        emit('response.output_item.done', output_index=0, item=message)
        reply.update(output=[message], status='completed', usage=dict(input_tokens=8, output_tokens=3, total_tokens=11))
        emit('response.completed', response=reply)


server = ThreadingHTTPServer(('127.0.0.1', 0), Chat)
print(server.server_port, flush=True)
server.serve_forever()
