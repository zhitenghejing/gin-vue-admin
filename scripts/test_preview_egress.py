import http.client
import http.server
import io
import json
from pathlib import Path
import tempfile
import threading
import unittest
import urllib.error
from unittest.mock import Mock, patch

import preview_egress as egress


class EgressTests(unittest.TestCase):
    def test_relay_falls_back_to_second_tls_resolver(self):
        opener = Mock()
        opener.open.side_effect = [urllib.error.URLError('offline'), io.BytesIO(
            b'{"Status":0,"Answer":[{"type":1,"data":"1.2.3.4","TTL":30}]}')]
        with patch.object(egress, 'CACHE', {}), patch.object(egress.urllib.request, 'build_opener', return_value=opener):
            self.assertEqual(egress.resolve('auth.example.test'), ['1.2.3.4'])
            self.assertEqual(egress.resolve('auth.example.test'), ['1.2.3.4'])
        self.assertEqual(opener.open.call_count, 2)
        self.assertTrue(opener.open.call_args.args[0].full_url.startswith('https://1.0.0.1/dns-query?'))

    def test_relay_is_not_an_open_proxy(self):
        with tempfile.TemporaryDirectory() as temporary:
            settings = Path(temporary) / 'settings.json'
            settings.write_text(json.dumps({'hosts': ['auth.example.test']}))
            with http.server.ThreadingHTTPServer(('127.0.0.1', 0), egress.Relay) as server:
                server.settings = settings
                worker = threading.Thread(target=server.serve_forever, daemon=True)
                worker.start()
                try:
                    with patch.object(egress, 'resolve') as resolve:
                        for target in ['other.example.test:443', '127.0.0.1:443', 'auth.example.test:80']:
                            connection = http.client.HTTPConnection('127.0.0.1', server.server_port, timeout=2)
                            try:
                                connection.request('CONNECT', target)
                                with connection.getresponse() as response:
                                    self.assertEqual(response.status, 403)
                            finally:
                                connection.close()
                        resolve.assert_not_called()
                finally:
                    server.shutdown()
                    worker.join()


if __name__ == '__main__':
    unittest.main()
