import hashlib
import json
import os
import signal
import socket
import sys
import time


def writable(path):
    try:
        open(path, "w").close()
        return True
    except OSError:
        return False


with open("/in/archive", "rb") as f:
    data = f.read()
if data == b"exit":
    sys.exit(3)
if data == b"not found":
    sys.exit(127)
if data == b"killed":
    os.kill(os.getpid(), signal.SIGKILL)
if data == b"memory":
    hog = b"x" * (1 << 30)
    sys.exit(0)
if data == b"sleep":
    time.sleep(60)
try:
    socket.create_connection(("1.1.1.1", 53), timeout=2).close()
    network = True
except OSError:
    network = False
with open("/out/probe.json", "w") as f:
    json.dump({"user": f"{os.getuid()}:{os.getgid()}", "network": network, "rootWritable": writable("/probe"), "inWritable": writable("/in/probe"), "env": sorted(os.environ), "archive": hashlib.sha256(data).hexdigest()}, f)
