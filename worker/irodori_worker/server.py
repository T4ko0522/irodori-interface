import json
import os
import socket
import socketserver
import stat
from http.server import BaseHTTPRequestHandler
from pathlib import Path

from .service import Service, WorkerError

MAX_BODY = 1024 * 1024


class UnixHTTPServer(socketserver.UnixStreamServer):
    def __init__(self, path: Path, service: Service, read_timeout: float = 10):
        self.service = service
        self.read_timeout = read_timeout
        super().__init__(str(path), Handler)

    def get_request(self):
        connection, address = super().get_request()
        connection.settimeout(self.read_timeout)
        return connection, address

    def handle_error(self, request, client_address):
        # BaseServer's default traceback may contain user input and paths.
        pass


class Handler(BaseHTTPRequestHandler):
    server: UnixHTTPServer

    def log_message(self, format, *args):
        pass

    def send_error(self, code, message=None, explain=None):
        self.respond(
            code, {"code": "invalid_request", "message": "Invalid HTTP request."}
        )

    def respond(self, status, body):
        payload = json.dumps(body).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(payload)))
        self.end_headers()
        self.wfile.write(payload)

    def do_GET(self):
        if self.path == "/health":
            self.respond(200, {"ready": True})
        else:
            self.respond(404, {"code": "not_found", "message": "Unknown endpoint."})

    def do_POST(self):
        try:
            if self.headers.get("Transfer-Encoding"):
                raise WorkerError("invalid_request", "Unsupported transfer encoding.")
            lengths = self.headers.get_all("Content-Length", [])
            if len(lengths) != 1:
                raise WorkerError("invalid_request", "Content-Length is required.")
            try:
                length = int(lengths[0])
            except ValueError:
                raise WorkerError(
                    "invalid_request", "Invalid Content-Length."
                ) from None
            if not 0 < length <= MAX_BODY:
                raise WorkerError("invalid_request", "Invalid body size.", 413)
            try:
                body = self.rfile.read(length)
                if len(body) != length:
                    raise ValueError()
                request = json.loads(body)
            except TimeoutError:
                raise WorkerError(
                    "request_timeout", "Request timed out.", 408
                ) from None
            except (ValueError, UnicodeDecodeError):
                raise WorkerError("invalid_request", "Invalid JSON.") from None
            result = self.server.service.handle(self.path, request)
            self.respond(200, result)
        except WorkerError as error:
            self.respond(error.status, {"code": error.code, "message": error.message})
        except Exception:
            self.respond(
                500, {"code": "inference_failed", "message": "Inference failed."}
            )


def serve(socket_path: Path, service: Service, read_timeout: float = 10):
    socket_path.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
    if socket_path.parent.is_symlink():
        raise ValueError("Socket directory must not be a symlink.")
    socket_path.parent.chmod(0o700)
    if socket_path.exists() or socket_path.is_symlink():
        if not stat.S_ISSOCK(socket_path.lstat().st_mode):
            raise ValueError("Socket path already exists.")
        with socket.socket(socket.AF_UNIX) as probe:
            try:
                probe.connect(str(socket_path))
            except ConnectionRefusedError:
                socket_path.unlink()
            else:
                raise ValueError("Worker is already running.")
    previous_umask = os.umask(0o077)
    try:
        with UnixHTTPServer(socket_path, service, read_timeout) as server:
            socket_path.chmod(0o600)
            try:
                server.serve_forever(poll_interval=0.1)
            finally:
                socket_path.unlink(missing_ok=True)
    finally:
        os.umask(previous_umask)
