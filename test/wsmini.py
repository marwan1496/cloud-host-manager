# Copyright (C) 2026 Marwan Shokry
# SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

"""A very small WebSocket client for the terminal test."""
import base64, os, socket, ssl, struct, time
class Term:
    def __init__(s, host, port, path, cookie, origin):
        s.c = ssl._create_unverified_context().wrap_socket(socket.create_connection((host, port), 60), server_hostname=host)
        s.c.sendall((f"GET {path} HTTP/1.1\r\nHost: {host}:{port}\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: {base64.b64encode(os.urandom(16)).decode()}\r\n"
                     f"Sec-WebSocket-Version: 13\r\nOrigin: {origin}\r\nCookie: {cookie}\r\n\r\n").encode())
        s.b = b""
        while b"\r\n\r\n" not in s.b: s.b += s.c.recv(4096)
        h, s.b = s.b.split(b"\r\n\r\n", 1); s.status = int(h.split()[1])
    def frame(s, op, d):
        k = os.urandom(4); n = len(d)
        s.c.sendall(bytes([0x80 | op]) + (bytes([0x80 | n]) if n < 126 else bytes([0xFE]) + struct.pack(">H", n)) + k + bytes(x ^ k[i % 4] for i, x in enumerate(d)))
    def need(s, n):
        while len(s.b) < n:
            d = s.c.recv(65536)
            if not d: raise EOFError
            s.b += d
        r, s.b = s.b[:n], s.b[n:]; return r
    def run(s, cmd, limit=90):
        if s.status != 101: return f"HTTP {s.status}"
        s.frame(1, b'{"rows":40,"cols":200}'); s.frame(2, cmd.encode()); out = b""; s.c.settimeout(limit)
        try:
            while b"\nDONE" not in out:
                op, n = s.need(2); n &= 127
                if n == 126: n = struct.unpack(">H", s.need(2))[0]
                elif n == 127: n = struct.unpack(">Q", s.need(8))[0]
                d = s.need(n)
                if op & 15 == 8: break
                out += d
        except (EOFError, TimeoutError, OSError): pass
        return out.decode(errors="replace")
