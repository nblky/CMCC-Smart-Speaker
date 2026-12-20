# SPDX-License-Identifier: GPL-2.0-only
"""Compare thresholds using the same constant-rate MP3 in an isolated container."""
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
import os
import re
import subprocess
import threading
import time

audio = Path('/input/tone.mp3').read_bytes()
byte_rate = 192_000 // 8


class Source(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_GET(self):
        _, speed, mode, _ = self.path.split('/')
        offset = int(self.headers.get('Range', 'bytes=0-').split('=')[1].split('-')[0])
        self.send_response(206 if offset else 200)
        self.send_header('Content-Length', str(len(audio) - offset))
        self.send_header('Content-Type', 'audio/mpeg')
        self.send_header('Accept-Ranges', 'bytes')
        if offset:
            self.send_header('Content-Range', f'bytes {offset}-{len(audio)-1}/{len(audio)}')
        self.end_headers()
        start = time.monotonic()
        for i in range(offset, len(audio), 2048):
            if mode == 'jitter' and i <= 10 * byte_rate < i + 2048:
                time.sleep(3.4)
            try:
                self.wfile.write(audio[i:i+2048])
            except (BrokenPipeError, ConnectionResetError):
                break
            deadline = start + (i + 2048 - offset) / (byte_rate * float(speed))
            time.sleep(max(0, deadline - time.monotonic()))


def trial(server, speed, early, mode='start', duration=5):
    env = os.environ.copy()
    env['CMCC_DLNA_EARLY_BUFFER'] = '1' if early else '0'
    uri = f'http://127.0.0.1:{server.server_port}/{speed}/{mode}/test.mp3'
    cmd = ['chroot', '/check', '/lib/ld-linux-aarch64.so.1', '--library-path',
           '/lib:/usr/lib', '/bench', str(duration), uri, mode]
    output = subprocess.check_output(cmd, timeout=16, env=env, text=True)
    stats = {k: int(v) for k, v in re.findall(r'(\w+)=(\d+)', output)}
    print(speed, mode, stats)
    assert stats['queue_ms'] == duration * 1000
    assert stats['high'] == (30 if early and duration == 5 else 99)
    if mode == 'pause':
        assert stats['first_ms'] >= 2600
    if mode == 'jitter':
        assert stats['last_ms'] >= 10500 and stats['max_gap_ms'] < 300
    return stats['first_ms']


if __name__ == '__main__':
    with ThreadingHTTPServer(('127.0.0.1', 0), Source) as server:
        threading.Thread(target=server.serve_forever, daemon=True).start()
        try:
            for rate in (1.25, 2, 30):
                original = trial(server, rate, False)
                candidate = trial(server, rate, True)
                assert candidate < original * 0.75 if rate < 3 else candidate < 1000
            trial(server, 2, True, duration=1.5)
            trial(server, 2, True, 'pause')
            trial(server, 2, True, 'jitter')
        finally:
            server.shutdown()
