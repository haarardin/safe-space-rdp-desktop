import importlib.util
import pathlib
import shutil
import socket
import ssl
import subprocess
import tempfile
import threading
import unittest

ROOT = pathlib.Path(__file__).parents[1]
spec = importlib.util.spec_from_file_location("split_health", ROOT / "scripts/split-health.py")
mod = importlib.util.module_from_spec(spec)
spec.loader.exec_module(mod)
namespace = {"__name__": "probe_test"}
exec(mod.CODE, namespace)
probe = namespace["probe"]


class SplitHealthTest(unittest.TestCase):
    def listener(self, handler):
        sock = socket.socket()
        sock.bind(("127.0.0.1", 0))
        sock.listen()
        sock.settimeout(4)
        self.addCleanup(sock.close)
        errors = []

        def serve():
            try:
                conn, _ = sock.accept()
                with conn:
                    conn.settimeout(4)
                    with conn.makefile("rb") as stream:
                        first = stream.readline()
                        while stream.readline() not in (b"\r\n", b""):
                            pass
                    if first != b"CONNECT 8.8.8.8:443 HTTP/1.1\r\n":
                        raise AssertionError("probe did not pin the numeric route")
                    conn.sendall(b"HTTP/1.1 200 Connection Established\r\nX-Test: yes\r\n\r\n")
                    handler(conn)
            except Exception as exc:
                errors.append(exc)

        thread = threading.Thread(target=serve)
        thread.start()
        self.addCleanup(lambda: thread.join(5))
        return sock.getsockname()[1], thread, errors

    def test_numeric_probe_names(self):
        self.assertEqual(mod.tls_name("8.8.8.8:443"), "dns.google")
        self.assertEqual(mod.tls_name("1.1.1.1:443"), "cloudflare-dns.com")
        self.assertEqual(mod.tls_name("9.9.9.9:443"), "9.9.9.9")
        self.assertEqual(mod.tls_name("9.9.9.9:80"), "")
        self.assertEqual(mod.tls_name("9.9.9.9:8443", "example.com"), "example.com")
        for value in ("bad\r\nHost: evil", "-x.com", "x/y"):
            with self.assertRaises(ValueError):
                mod.tls_name("8.8.8.8:443", value)

    def test_connect_200_is_not_healthy(self):
        port, thread, errors = self.listener(lambda conn: None)
        with self.assertRaises(OSError):
            probe("127.0.0.1", "8.8.8.8:443", "dns.google", port=port)
        thread.join(5)
        self.assertFalse(errors)

    @unittest.skipUnless(shutil.which("openssl"), "requires openssl for test certificate")
    def test_verified_https_and_wrong_name(self):
        with tempfile.TemporaryDirectory() as temp:
            cert = pathlib.Path(temp) / "cert.pem"
            key = pathlib.Path(temp) / "key.pem"
            subprocess.run(["openssl", "req", "-x509", "-newkey", "rsa:2048",
                            "-nodes", "-days", "1", "-subj", "/CN=fixture.test",
                            "-addext", "subjectAltName=DNS:fixture.test",
                            "-keyout", str(key), "-out", str(cert)],
                           check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            client = ssl.create_default_context(cafile=str(cert))
            server = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
            server.load_cert_chain(cert, key)

            def https(conn):
                try:
                    with server.wrap_socket(conn, server_side=True) as tls:
                        with tls.makefile("rb") as stream:
                            if stream.readline() != b"GET / HTTP/1.1\r\n":
                                raise AssertionError("missing HTTPS request")
                            while stream.readline() not in (b"\r\n", b""):
                                pass
                        tls.sendall(b"HTTP/1.1 200 OK\r\nContent-Length: 5\r\nConnection: close\r\n\r\nhello")
                except ssl.SSLError:
                    pass  # wrong name is rejected by the client

            port, thread, errors = self.listener(https)
            self.assertEqual(probe("127.0.0.1", "8.8.8.8:443", "fixture.test", client, port), (200, 5))
            thread.join(5)
            self.assertFalse(errors)
            port, thread, errors = self.listener(https)
            with self.assertRaises(ssl.SSLCertVerificationError):
                probe("127.0.0.1", "8.8.8.8:443", "wrong.test", client, port)
            thread.join(5)
            self.assertFalse(errors)


if __name__ == "__main__":
    unittest.main()
