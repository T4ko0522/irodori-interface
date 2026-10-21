"""Fetch complete pinned snapshots outside the Nix store and repository."""

import argparse
import json
from pathlib import Path

from huggingface_hub import snapshot_download

from irodori_worker.models import MODELS, UPSTREAM_REVISION


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--models", type=Path, required=True)
    parser.add_argument("--local-files-only", action="store_true")
    args = parser.parse_args()
    args.models.mkdir(parents=True, exist_ok=True, mode=0o700)
    entries = {}
    for name, spec in MODELS.items():
        # No allow_patterns: tokenizer/config and every model shard are included.
        path = snapshot_download(
            repo_id=spec["repo"],
            revision=spec["revision"],
            local_files_only=args.local_files_only,
        )
        entries[name] = {**spec, "path": str(Path(path).resolve())}
    manifest = {"upstream_revision": UPSTREAM_REVISION, "models": entries}
    temporary = args.models / "manifest.json.tmp"
    temporary.write_text(json.dumps(manifest, indent=2) + "\n")
    temporary.replace(args.models / "manifest.json")


if __name__ == "__main__":
    main()
