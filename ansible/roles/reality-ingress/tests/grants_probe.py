"""Helper of the OS matrix (scripts/test/ansible-os/run.sh, #576). It runs on the test host, with python3 only.

serve <port>...            a SOCKS5 stub on each loopback port; it answers "socks-<port> <requested address>"
configure <base> <config>  writes the base config plus one loopback SOCKS inbound (port + 10000) for each group outbound,
                           and one for port 1058, which belongs to no group
ask <port> <expected>      asks for 100.64.0.99:80 through the SOCKS inbound and compares the answer
"""
import json
import socket
import socketserver
import sys
import threading
import time

TARGET = ("100.64.0.99", 80)


def read(sock, n):
    data = b""
    while len(data) < n:
        part = sock.recv(n - len(data))
        if not part:
            raise EOFError("connection closed")
        data += part
    return data


class Stub(socketserver.BaseRequestHandler):
    def handle(self):
        read(self.request, read(self.request, 2)[1])
        self.request.sendall(b"\x05\x00")
        if read(self.request, 4)[3] != 1:
            return
        addr = socket.inet_ntoa(read(self.request, 4))
        port = int.from_bytes(read(self.request, 2), "big")
        self.request.sendall(b"\x05\x00\x00\x01" + bytes(6))
        read(self.request, 4)
        self.request.sendall(f"socks-{self.server.server_address[1]} {addr}:{port}".encode())


def serve(ports):
    socketserver.ThreadingTCPServer.allow_reuse_address = True
    for port in ports:
        server = socketserver.ThreadingTCPServer(("127.0.0.1", int(port)), Stub)
        threading.Thread(target=server.serve_forever).start()


def configure(base, config):
    with open(base) as f:
        cfg = json.load(f)
    cfg["outbounds"].append({"tag": "via-tailnet-none", "protocol": "socks",
                             "settings": {"servers": [{"address": "127.0.0.1", "port": 1058}]}})
    for out in [o for o in cfg["outbounds"] if o["tag"].startswith("via-tailnet-")]:
        port = out["settings"]["servers"][0]["port"] + 10000
        cfg["inbounds"].append({"tag": f"test-{port}", "listen": "127.0.0.1", "port": port, "protocol": "socks",
                                "settings": {"auth": "noauth"}})
        cfg["routing"]["rules"].insert(0, {"type": "field", "inboundTag": [f"test-{port}"], "outboundTag": out["tag"]})
    with open(config, "w") as f:
        json.dump(cfg, f)


def ask(port, expected):
    for _ in range(20):  # xray needs a moment to listen after its restart
        try:
            sock = socket.create_connection(("127.0.0.1", int(port)), timeout=5)
            break
        except ConnectionRefusedError:
            time.sleep(0.5)
    else:
        sys.exit(f"nothing listens on {port}")
    with sock:
        sock.sendall(b"\x05\x01\x00")
        read(sock, 2)
        sock.sendall(b"\x05\x01\x00\x01" + socket.inet_aton(TARGET[0]) + TARGET[1].to_bytes(2, "big"))
        read(sock, 10)
        sock.sendall(b"ping")
        got = read(sock, len(expected)).decode()
    if got != expected:
        sys.exit(f"got {got!r}, expected {expected!r}")


if __name__ == "__main__":
    if sys.argv[1] == "serve":
        serve(sys.argv[2:])
    else:
        {"configure": configure, "ask": ask}[sys.argv[1]](*sys.argv[2:])
