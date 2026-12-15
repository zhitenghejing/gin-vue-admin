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

    def test_early_disconnect_only_retries_initial_tls_hello(self):
        # A pipelined application record must stay with the original
        # connection even if a server closed before replying to ClientHello.
        hello = b'\x16\x03\x01\x00\x08\x01\x00\x00\x04TEST'
        trailing = b'\x17\x03\x03\x00\x04DATA'
        reader = io.BytesIO(hello + trailing)
        first, second, third = Mock(), Mock(), Mock()
        first.recv.return_value = b''
        second.recv.side_effect = TimeoutError()
        third.recv.return_value = b'\x16'
        with patch.object(egress.socket, 'create_connection', side_effect=[first, second, third]) as dial:
            chosen = egress.connect_hello(reader, ['1.2.3.4', '1.2.3.5'])
        self.assertIs(chosen, third)
        self.assertEqual([call.args[0] for call in dial.call_args_list],
                         [('1.2.3.4', 443), ('1.2.3.5', 443), ('1.2.3.4', 443)])
        for conn in (first, second, third):
            conn.sendall.assert_called_once_with(hello)
            conn.recv.assert_called_once_with(1, egress.socket.MSG_PEEK)
        first.close.assert_called_once()
        second.close.assert_called_once()
        third.close.assert_not_called()
        self.assertEqual(reader.read(), trailing)

    def test_hello_never_retries_alert_or_malformed_message(self):
        hello = b'\x16\x03\x01\x00\x08\x01\x00\x00\x04TEST'
        addresses = ['1.2.3.4', '1.2.3.5']
        with patch.object(egress.socket, 'create_connection') as dial:
            for invalid in (b'', b'GET /', b'\x17' + hello[1:], hello[:5] + b'\x02' + hello[6:],
                            hello[:-1], hello[:7] + b'\x00\x01' + hello[9:], b'\x16\x03\x03\xff\xff'):
                with self.assertRaises(OSError):
                    egress.connect_hello(io.BytesIO(invalid), addresses)
            dial.assert_not_called()
            dial.return_value.recv.return_value = b'\x15'
            self.assertIs(egress.connect_hello(io.BytesIO(hello), addresses), dial.return_value)
            dial.assert_called_once()

    def test_early_failure_has_bounded_attempts(self):
        with patch.object(egress.socket, 'create_connection', side_effect=TimeoutError()) as dial:
            with self.assertRaises(OSError):
                egress.connect_hello(io.BytesIO(b'\x16\x03\x01\x00\x08\x01\x00\x00\x04TEST'), ['1.2.3.4'])
            self.assertEqual(dial.call_count, 3)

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
