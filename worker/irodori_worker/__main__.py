import argparse
import sys
from pathlib import Path

from .runtime import Inference, check_imports
from .server import serve
from .service import Service


def main():
    parser = argparse.ArgumentParser(description="Serialized local Irodori worker")
    parser.add_argument("--socket", type=Path)
    parser.add_argument("--data-dir", type=Path)
    parser.add_argument("--models", type=Path)
    parser.add_argument("--device", choices=("mps", "cpu"), default="mps")
    parser.add_argument("--check-imports", action="store_true")
    args = parser.parse_args()
    if args.check_imports:
        try:
            check_imports()
        except Exception:
            print("Inference dependencies could not be imported.", file=sys.stderr)
            return 1
        print("Inference imports OK.")
        return 0
    if args.socket is None or args.data_dir is None or args.models is None:
        parser.error("--socket, --data-dir and --models are required")
    try:
        inference = Inference(args.models, args.data_dir, args.device)
        service = Service(args.data_dir, inference)
        serve(args.socket, service)
    except KeyboardInterrupt:
        return 0
    except Exception:
        print("Worker startup failed.", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
