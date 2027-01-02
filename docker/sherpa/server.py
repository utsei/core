#!/usr/bin/env python3
"""Lightweight HTTP server for Sherpa-ONNX Zipformer speech-to-text."""

from email.parser import BytesParser
from email.policy import default as email_default_policy
import glob
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
import subprocess
import sys
import threading

import numpy as np
import sherpa_onnx

SAMPLE_RATE = 16000
MAX_AUDIO_BYTES = 25 * 1024 * 1024


def find_model_file(model_dir: str, prefix: str) -> str:
    int8_matches = sorted(glob.glob(os.path.join(model_dir, f"{prefix}*.int8.onnx")))
    if int8_matches:
        return int8_matches[0]
    matches = sorted(glob.glob(os.path.join(model_dir, f"{prefix}*.onnx")))
    if matches:
        return matches[0]
    raise FileNotFoundError(f"missing {prefix}*.onnx in {model_dir}")


def load_recognizer() -> tuple[sherpa_onnx.OfflineRecognizer, str]:
    model_dir = os.environ.get("SHERPA_MODEL_DIR", "/models")
    threads = max(1, int(os.environ.get("SHERPA_THREADS", "2")))

    tokens = os.path.join(model_dir, "tokens.txt")
    if not os.path.isfile(tokens):
        raise FileNotFoundError(f"missing tokens.txt in {model_dir}")

    encoder = find_model_file(model_dir, "encoder")
    decoder = find_model_file(model_dir, "decoder")
    joiner = find_model_file(model_dir, "joiner")

    decoding_method = os.environ.get("SHERPA_DECODING_METHOD", "modified_beam_search")
    max_active_paths = max(1, int(os.environ.get("SHERPA_MAX_ACTIVE_PATHS", "4")))

    recognizer = sherpa_onnx.OfflineRecognizer.from_transducer(
        tokens=tokens,
        encoder=encoder,
        decoder=decoder,
        joiner=joiner,
        num_threads=threads,
        sample_rate=SAMPLE_RATE,
        feature_dim=80,
        decoding_method=decoding_method,
        max_active_paths=max_active_paths,
    )
    model_label = os.environ.get("SHERPA_MODEL_NAME", os.path.basename(encoder))
    print(
        f"sherpa-onnx ready: model={model_label} encoder={os.path.basename(encoder)} "
        f"threads={threads} decoding={decoding_method}",
        flush=True,
    )
    return recognizer, model_label


def extract_audio_bytes(content_type: str, raw_body: bytes) -> bytes:
    if "multipart/form-data" not in content_type.lower():
        return raw_body
    header = f"Content-Type: {content_type}\r\nMIME-Version: 1.0\r\n\r\n".encode("utf-8")
    msg = BytesParser(policy=email_default_policy).parsebytes(header + raw_body)
    if not msg.is_multipart():
        raise ValueError("invalid multipart payload")
    for part in msg.iter_parts():
        if part.get_param("name", header="content-disposition") == "file":
            payload = part.get_payload(decode=True)
            if payload:
                return payload
    raise ValueError("multipart field 'file' is required")


def decode_to_pcm16(audio_bytes: bytes) -> bytes:
    proc = subprocess.run(
        [
            "ffmpeg",
            "-hide_banner",
            "-loglevel",
            "error",
            "-threads", "1",
            "-filter_threads", "1",
            "-vn",
            "-i",
            "pipe:0",
            "-af",
            "highpass=f=80",
            "-f",
            "s16le",
            "-acodec",
            "pcm_s16le",
            "-ar",
            str(SAMPLE_RATE),
            "-ac",
            "1",
            "pipe:1",
        ],
        input=audio_bytes,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        check=False,
    )
    if proc.returncode != 0:
        err = proc.stderr.decode("utf-8", errors="replace").strip()
        raise RuntimeError(err or "ffmpeg failed to decode audio")
    return proc.stdout


def main() -> None:
    recognizer, model_label = load_recognizer()
    decode_lock = threading.Lock()
    host = os.environ.get("SHERPA_HOST", "0.0.0.0")
    port = int(os.environ.get("SHERPA_PORT", "8178"))
    language = os.environ.get("SHERPA_LANGUAGE", "en")

    class Handler(BaseHTTPRequestHandler):
        def log_message(self, fmt: str, *args) -> None:
            sys.stdout.write(f"sherpa-server: {fmt % args}\n")
            sys.stdout.flush()

        def _send_json(self, status: int, payload: dict) -> None:
            body = json.dumps(payload).encode("utf-8")
            self.send_response(status)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

        def do_GET(self) -> None:
            if self.path.split("?", 1)[0] == "/healthz":
                self._send_json(200, {"status": "ok", "model": model_label})
                return
            self._send_json(404, {"error": "not found"})

        def do_POST(self) -> None:
            path = self.path.split("?", 1)[0]
            if path not in ("/inference", "/transcribe"):
                self._send_json(404, {"error": "not found"})
                return

            try:
                content_length = int(self.headers.get("Content-Length", "0"))
            except ValueError:
                self._send_json(400, {"error": "invalid Content-Length"})
                return
            if content_length <= 0:
                self._send_json(400, {"error": "audio payload is required"})
                return
            if content_length > MAX_AUDIO_BYTES:
                self._send_json(413, {"error": "audio payload exceeds maximum size"})
                return

            # Serialize decoding too, so queued uploads cannot each launch FFmpeg
            # and hold a complete waveform while the recognizer is busy.
            with decode_lock:
                self.transcribe(content_length)

        def transcribe(self, content_length: int) -> None:
            self.connection.settimeout(30)
            raw_body = self.rfile.read(content_length)
            content_type = self.headers.get("Content-Type", "")
            try:
                audio_bytes = extract_audio_bytes(content_type, raw_body)
                del raw_body
                if not audio_bytes:
                    self._send_json(400, {"error": "audio payload is empty"})
                    return
                pcm_bytes = decode_to_pcm16(audio_bytes)
            except ValueError as exc:
                self._send_json(400, {"error": str(exc)})
                return
            except RuntimeError as exc:
                self._send_json(400, {"error": f"audio decode failed: {exc}"})
                return

            samples = np.frombuffer(pcm_bytes, dtype="<i2").astype(np.float32)
            samples *= 1.0 / 32768.0
            del pcm_bytes, audio_bytes
            duration = round(len(samples) / float(SAMPLE_RATE), 3)

            if samples.size == 0:
                self._send_json(200, {"text": "", "language": language, "duration": 0.0})
                return

            stream = recognizer.create_stream()
            stream.accept_waveform(SAMPLE_RATE, samples)
            recognizer.decode_stream(stream)
            text = " ".join(stream.result.text.strip().split())

            self._send_json(
                200,
                {
                    "text": text,
                    "language": language,
                    "duration": duration,
                    "model": model_label,
                },
            )

    server = ThreadingHTTPServer((host, port), Handler)
    print(f"sherpa-server listening on {host}:{port}", flush=True)
    server.serve_forever()


if __name__ == "__main__":
    main()
