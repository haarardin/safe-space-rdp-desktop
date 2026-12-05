import importlib.util
import pathlib
import socket
import sys
import threading
import unittest

spec = importlib.util.spec_from_file_location("rdp_relay", pathlib.Path(__file__).parents[1] / "scripts/rdp-relay.py")
relay = importlib.util.module_from_spec(spec)
spec.loader.exec_module(relay)


class TestPolicy(unittest.TestCase):
    def test_multiple_networks(self):
        _, nets = relay.policy("192.168.88.240", 3389,
                              ["192.168.88.0/24", "10.20.0.0/16", "172.20.1.5/32"])
        for ip in ("192.168.88.1", "10.20.255.1", "172.20.1.5"):
            self.assertTrue(relay.permitted(ip, nets))
        for ip in ("192.168.89.1", "10.21.0.1", "172.20.1.6", "127.0.0.1"):
            self.assertFalse(relay.permitted(ip, nets))

    def test_invalid_fails_closed(self):
        for cidrs in ([], ["0.0.0.0/0"], ["192.168.88.240/24"], ["::1/128"], ["bad"]):
            with self.subTest(cidrs=cidrs), self.assertRaises(ValueError):
                relay.policy("0.0.0.0", 3389, cidrs)
        with self.assertRaises(ValueError):
            relay.policy("not-an-address", 3389, ["127.0.0.1/32"])

    def test_real_tcp_multiple_sources(self):
        # Linux routes all of 127/8 to loopback; no privileges or Podman needed.
        _, nets = relay.policy("127.0.0.1", 3389, ["127.0.0.2/32", "127.0.0.4/32"])
        stop = threading.Event()
        with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as listener:
            listener.bind(("127.0.0.1", 0))
            listener.listen()
            command = [sys.executable, "-c",
                       "import os; data=os.read(0, 64); os.write(1, b'echo:'+data)"]
            thread = threading.Thread(target=relay.serve, args=(listener, nets, command, stop))
            thread.start()
            try:
                for source in ("127.0.0.2", "127.0.0.4"):
                    with socket.create_connection(listener.getsockname(), 3,
                                                  source_address=(source, 0)) as client:
                        client.sendall(b"hello")
                        self.assertEqual(client.recv(64), b"echo:hello")
                with socket.create_connection(listener.getsockname(), 3,
                                              source_address=("127.0.0.3", 0)) as client:
                    try:
                        client.sendall(b"hello")
                        self.assertEqual(client.recv(64), b"")
                    except ConnectionResetError:
                        pass
            finally:
                stop.set()
                thread.join(5)
                self.assertFalse(thread.is_alive())
