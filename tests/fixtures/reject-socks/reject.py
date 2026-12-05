"""SOCKS5 fixture: accept negotiation, reject every CONNECT, no outbound socket."""
import socketserver
import sys


class Reject(socketserver.StreamRequestHandler):
    def handle(self):
        self.request.settimeout(3)
        try:
            greeting = self.rfile.read(2)
            if len(greeting) != 2 or greeting[0] != 5:
                return
            methods = self.rfile.read(greeting[1])
            if 0 not in methods:
                self.wfile.write(b"\x05\xff")
                return
            self.wfile.write(b"\x05\x00")
            request = self.rfile.read(10)
            if len(request) == 10 and request[:4] == b"\x05\x01\x00\x01":
                self.wfile.write(b"\x05\x04\x00\x01" + b"\x00" * 6)
        except OSError:
            pass


class Server(socketserver.ThreadingTCPServer):
    daemon_threads = True
    allow_reuse_address = True


with Server((sys.argv[1], 1080), Reject) as server:
    server.serve_forever()
