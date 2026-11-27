import hashlib
import json
import os
import sys
import time

with open(os.path.join(sys.argv[1], "archive"), "rb") as f:
    data = f.read()
if data == b"exit":
    sys.exit(3)
if data == b"sleep":
    time.sleep(60)
with open(os.path.join(sys.argv[2], "probe.json"), "w") as f:
    json.dump({"env": sorted(os.environ), "archive": hashlib.sha256(data).hexdigest()}, f)
