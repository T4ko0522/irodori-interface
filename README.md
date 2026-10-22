# Irodori Interface

このMacで動かす、日本語音声生成APIと共有プリセット管理Web UI。GoがEd25519認証・共有プリセット・SQLiteの生成キュー・音声配信とGCを担当し、Python常駐ワーカーがIrodori-TTSをMPSで実行する。

[API契約](docs/api-contract.md)、[技術検証](docs/technical-validation.md)、[実装計画](docs/implementation-plan.md)、[デプロイ手順](docs/deployment.md)、[運用と残課題](docs/operations.md)、[Web UI計画](docs/web-ui-plan.md)を参照。

## 開発と起動

Nix導入済みのApple Silicon Macで実行する。Go/Python/uvとネイティブ依存はflake.lock、Python依存はuv.lock、推論コードと重みは別々のrevisionで固定する。通常テストはモデルやPyTorchを必要としない。

```sh
nix develop
uv sync --locked
npm --prefix web ci
bash scripts/check.sh lint
go test -race ./internal/auth
go test -race ./internal/api
uv run --locked pytest worker/tests
```

上記テストは変更対象に応じて選ぶ。全体テスト・buildはGitHub Actionsで実行する。

実推論の準備:

```sh
uv sync --locked --extra inference
uv run --locked --extra inference python scripts/prepare_models.py --models models
uv run --locked --extra inference python -m irodori_worker \
  --socket "$PWD/data/worker.sock" --data-dir "$PWD/data" --models "$PWD/models"
```

モデル重みはHugging Faceの通常キャッシュへ保存し、models/manifest.jsonが固定snapshotを参照する。既に取得済みならprepare_models.pyに `--local-files-only` を付けられる。data/とmodels/はGitに含めない。推論依存の導入には数GB以上の空き容量と初回ネットワーク接続が必要。

別ターミナルでAPIを起動:

```sh
nix develop
go run ./cmd/irodori serve --data-dir "$PWD/data" \
  --socket "$PWD/data/worker.sock" --authority 127.0.0.1:8080
```

## Web UI

`web/` は SvelteKit・shadcn-svelte・Tailwind CSS を使う管理画面。Node 24.21.0 / npm 11.19.0 は Nix 環境と合わせて固定する。APIとは別のCloudflare Workerへ配備する。

```sh
nix develop
npm --prefix web ci
cp web/.env.example web/.env
npm --prefix web run dev
```

APIを `--authority localhost:8080 --cors-origins http://localhost:5173` で起動する（上のAPI単体例のauthorityから変更する）。登録済み鍵のIDとPKCS#8秘密鍵を画面で読み込み、キャラクター・スタイル・参照音声と生成済み音声を管理する。「生成音声」画面ではキャラクター・スタイル・テキストを指定して音声生成をリクエストし、生成状態を確認できる。秘密鍵はブラウザーのlocalStorageへ保存され、API・Workerへ送信しない。保存する端末とブラウザープロファイルを限定する。

```sh
npm --prefix web run check
npm --prefix web test
npm --prefix web run build
```

テストはロジックのみ。配備は[デプロイ手順](docs/deployment.md)、鍵削除と日常運用は[運用手順](docs/operations.md)を参照。

## 鍵と呼び出し

本番の秘密鍵は呼び出し元PCで生成する。以下はローカル動作確認の例。keygenは既存ファイルを上書きしない。鍵をGitへ追加しない。

```sh
go run ./cmd/irodori keygen --private /tmp/irodori-private.pem --public /tmp/irodori-public.pem
go run ./cmd/irodori keys add --data-dir "$PWD/data" \
  --id laptop --name Laptop --public /tmp/irodori-public.pem
go run ./cmd/irodori keys list --data-dir "$PWD/data"
go run ./cmd/irodori request --url http://127.0.0.1:8080/characters \
  --key-id laptop --private /tmp/irodori-private.pem
```

参照WAVをAPI契約どおりbase64にしてcharacter.jsonを用意し、`request --method POST --body character.json` でキャラクターを登録する。応答のidをgeneration.jsonのcharacter_idに指定する。

```json
{"text":"こんにちは。","character_id":"登録時のID"}
```

```sh
go run ./cmd/irodori request --url http://127.0.0.1:8080/generations \
  --method POST --body generation.json --idempotency-key sample-001 \
  --key-id laptop --private /tmp/irodori-private.pem
```

鍵の権限は `keys add --role admin|generation` で指定する（省略時は `admin`、既存鍵も `admin`）。音声生成専用の鍵は次のように登録する。

```sh
go run ./cmd/irodori keygen --private /tmp/irodori-generator-private.pem --public /tmp/irodori-generator-public.pem
go run ./cmd/irodori keys add --data-dir "$PWD/data" \
  --id generator --name Generator --public /tmp/irodori-generator-public.pem --role generation
```

`generation` は音声生成とその鍵の生成状態・完成音声の取得、キャラクター・スタイルの参照を許可する。プリセットの変更・参照音声の取得・キャンセルはできない。`admin` は全員の生成音声と生成元の鍵IDを確認できる。Web UIも権限に合わせて編集操作を表示する。

同じCLIでstatus_urlをポーリングし、成功後audio_urlを `--output /tmp/generated.wav` で取得する。失効は `keys revoke --data-dir ... --id laptop`。公開時のauthorityはドメインに合わせる。

## 依存とCI

推論optional依存には、固定upstreamの学習/UI依存を除くためuvのdependency-metadataを使用する。実際に必要な推論依存をpyproject.tomlに列挙し、upstream更新時はimportと実推論を再検証する。通常環境と実推論環境を混同しない。

PRではモデルなしのテスト・race検出・静的解析・Python型チェックとbuildを実行し、macOS arm64で推論依存のimportも確認する。ActionsはSHA固定。タグでは同じコミットの検証後にApple Silicon用バイナリとワーカー・lockfile・設定例をリリースする。自動デプロイは行わない。

GoとActionsはDependabot、NixとPythonのlockは週次workflowで更新PRを作る。更新workflow内で通常検証するため、GITHUB_TOKENで作ったPRが追加workflowを起動しない場合も検証結果を確認できる。リポジトリ設定でActionsのPR作成権限を有効にする必要がある。固定モデル・推論コード・直接固定した推論依存の変更は手動レビューで扱う。
