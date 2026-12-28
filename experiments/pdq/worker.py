"""Private staging worker. Only retain successful PDQ fingerprints, never image bytes."""
from concurrent.futures import ThreadPoolExecutor
from functools import lru_cache
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import io
import json
import multiprocessing as mp
from threading import BoundedSemaphore
from urllib.parse import quote
from urllib.request import urlopen

import numpy as np
import pdqhash
from pillow_heif import register_heif_opener
from PIL import Image, ImageOps

register_heif_opener()
# Acquire before reading the HTTP body. Queued requests stay in the socket
# instead of retaining a full-size image per request in Python.
slots = BoundedSemaphore(4)
downloads = ThreadPoolExecutor(max_workers=4)


@lru_cache(maxsize=20000)
def fingerprint(did, cid):
    path = quote(did, safe=':') + '/' + quote(cid, safe='')
    with slots:
        with urlopen('http://appview:8080/img/' + path, timeout=12) as res:
            return dispatch(res.read())


def hash_bytes(data):
    with Image.open(io.BytesIO(data)) as original:
        # Ask the JPEG decoder to downsample before allocating the full raster.
        if original.width * original.height > 32_000_000:
            original.draft('RGB', (1024, 1024))
        if original.width * original.height > 32_000_000:
            raise ValueError('image too large')
        ImageOps.exif_transpose(original, in_place=True)
        image = original if original.mode == 'RGB' else original.convert('RGB')
        thumb = image.resize((256, 256), Image.Resampling.LANCZOS)
    bits, quality = pdqhash.compute(np.asarray(thumb))
    return {'hash': np.packbits(bits).tobytes().hex(), 'quality': int(quality)}


def dispatch(data):
    # A native decoder crash can lose a task. Bound the wait and let the
    # caller retry it on the replacement process.
    return decoders.apply_async(hash_bytes, (data,)).get(timeout=12)


def lookup(item):
    try:
        return fingerprint(item['did'], item['cid'])
    except (OSError, ValueError, SyntaxError, Image.DecompressionBombError, mp.TimeoutError):
        return None


class Handler(BaseHTTPRequestHandler):
    def do_POST(self):
        length = int(self.headers.get('Content-Length', 0))
        if self.path == '/fingerprint':
            if not 0 < length <= 20_000_000:
                self.send_error(413)
                return
            try:
                with slots:
                    result = dispatch(self.rfile.read(length))
            except mp.TimeoutError:
                self.send_error(503)
                return
            except (OSError, ValueError, SyntaxError, Image.DecompressionBombError):
                self.send_error(422)
                return
            self.send_json(result)
            return
        if self.path != '/hash' or not 0 < length <= 65536:
            self.send_error(400)
            return
        items = json.loads(self.rfile.read(length))
        if not isinstance(items, list) or len(items) > 50:
            self.send_error(400)
            return
        results = {item['cid']: result for item, result in zip(items, downloads.map(lookup, items))}
        self.send_json(results)

    def send_json(self, result):
        body = json.dumps(result).encode()
        self.send_response(200)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', str(len(body)))
        self.end_headers()
        self.wfile.write(body)


if __name__ == '__main__':
    # Reclaim native decoder allocations even if the allocator retains pages.
    with mp.get_context('spawn').Pool(2, maxtasksperchild=128) as decoders:
        with ThreadingHTTPServer(('0.0.0.0', 8011), Handler) as server:
            server.serve_forever()
