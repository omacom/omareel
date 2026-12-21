#!/usr/bin/env python3
"""FFmpeg stand-in for export backpressure tests (selected via a private PATH)."""
import os
import sys
import time

ffmpeg = os.environ["REEL_TEST_REAL_FFMPEG"]
# The decoder also invokes ffmpeg. Only intercept the raw frames sent on stdin.
if not any(a == "-i" and b == "-" for a, b in zip(sys.argv[1:], sys.argv[2:])):
    os.execv(ffmpeg, [ffmpeg, *sys.argv[1:]])

mode = os.environ["REEL_TEST_ENCODER_MODE"]
if mode == "stalled":
    time.sleep(60)
elif mode == "finalizing":
    while sys.stdin.buffer.read(65536):
        pass
    time.sleep(60)
elif mode == "failed":
    sys.exit(7)
elif mode == "slow":
    os.execv(ffmpeg, [ffmpeg, "-readrate", os.environ.get("REEL_TEST_READRATE", "0.5"), *sys.argv[1:]])
elif mode == "vaapi-fails":
    # A VA-API encoder that passed its probe but will not start; any other encodes for real.
    if "h264_vaapi" in sys.argv:
        sys.exit("simulated VA-API failure")
    os.execv(ffmpeg, [ffmpeg, *sys.argv[1:]])
elif mode == "vaapi-fails-after-first-frame":
    # Like an encoder that reads the whole first raw frame before avcodec_open2 fails.
    if "h264_vaapi" in sys.argv:
        width = height = 0
        pix_fmt = "rgba"
        for i, arg in enumerate(sys.argv):
            if arg == "-s:v" and i + 1 < len(sys.argv):
                width, height = (int(v) for v in sys.argv[i + 1].split("x"))
            elif arg == "-pix_fmt" and i + 1 < len(sys.argv):
                pix_fmt = sys.argv[i + 1]
        frame_bytes = width * height * 3 // 2 if pix_fmt == "nv12" else width * height * 4
        remaining = frame_bytes
        while remaining > 0:
            chunk = sys.stdin.buffer.read(min(65536, remaining))
            if not chunk:
                break
            remaining -= len(chunk)
        sys.stderr.write("[vost#0:0/h264_vaapi] Could not open encoder before EOF\n"
                         "[enc:h264_vaapi] Task finished with error: Invalid argument\n")
        sys.exit(1)
    os.execv(ffmpeg, [ffmpeg, *sys.argv[1:]])
else:
    sys.exit("Unknown test encoder mode: " + mode)
