#!/usr/bin/env bash
set -euo pipefail
case "${1:-}" in
  lint)
    test -z "$(gofmt -l cmd internal)"
    golangci-lint run ./...
    uv run --locked ruff check worker scripts tests
    uv run --locked ruff format --check worker scripts tests
    uv run --locked mypy worker/irodori_worker
    nixfmt --check flake.nix
    actionlint
    shellcheck scripts/check.sh
    npm --prefix web run check
    npm --prefix web run format:check
    ;;
  ci)
    if [[ "${CI:-}" != true ]]; then
      echo 'ci runs the complete suite; use affected package/test paths locally' >&2
      exit 2
    fi
    bash scripts/check.sh lint
    go test -race ./...
    uv run --locked pytest worker/tests tests
    go build -o bin/irodori ./cmd/irodori
    npm --prefix web test
    npm --prefix web run build
    ;;
  *)
    echo 'usage: scripts/check.sh lint | ci' >&2
    exit 2
    ;;
esac
