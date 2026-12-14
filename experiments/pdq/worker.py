"""Private staging worker. Only retain successful PDQ fingerprints, never image bytes."""
from concurrent.futures import ThreadPoolExecutor
from functools import lru_cache
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import io
import json
from threading import BoundedSemaphore
from urllib.parse import quote
from urllib.request import urlopen

import numpy as np
import pdqhash
from pillow_heif import register_heif_opener
from PIL import Image, ImageOps

register_heif_opener()
pool = ThreadPoolExecutor(max_workers=4)
decoders = BoundedSemaphore(2)


@lru_cache(maxsize=20000)
def fingerprint(did, cid):
    path = quote(did, safe=':') + '/' + quote(cid, safe='')
    with urlopen('http://appview:8080/img/' + path, timeout=12) as res:
        data = res.read()
    return hash_bytes(data)


def hash_bytes(data):
    with decoders, Image.open(io.BytesIO(data)) as original:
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


def lookup(item):
    try:
        return fingerprint(item['did'], item['cid'])
    except (OSError, ValueError, Image.DecompressionBombError):
        return None


class Handler(BaseHTTPRequestHandler):
    def do_POST(self):
        length = int(self.headers.get('Content-Length', 0))
        if self.path == '/fingerprint':
            if not 0 < length <= 20_000_000:
                self.send_error(413)
                return
            try:
                result = hash_bytes(self.rfile.read(length))
            except (OSError, ValueError, Image.DecompressionBombError):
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
        results = {item['cid']: result for item, result in zip(items, pool.map(lookup, items))}
        self.send_json(results)

    def send_json(self, result):
        body = json.dumps(result).encode()
        self.send_response(200)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', str(len(body)))
        self.end_headers()
        self.wfile.write(body)


if __name__ == '__main__':
    ThreadingHTTPServer(('0.0.0.0', 8011), Handler).serve_forever()
