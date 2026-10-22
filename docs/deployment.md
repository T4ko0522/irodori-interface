# デプロイ手順

Apple Silicon MacでPython推論ワーカーとGo APIを動かし、Cloudflare TunnelでAPIを公開する。Web UIは別のCloudflare Workerへ配備する。CIはリリース成果物の作成までで、自動デプロイは行わない。

この文書は実行用の手順。公開ドメイン・Tunnel・LaunchAgent・別PCからの疎通は未設定/未検証。データ保存・バックアップ・残課題は[運用手順](operations.md)を参照。

## 1. 前提と配置を決める

- 配備先: Nix導入済みのApple Silicon Mac。モデル取得用のネットワークと数GB以上の空き容量が必要。
- Cloudflare: APIドメインを管理するアカウント、Tunnel/DNSとWorkersを操作できる権限、別途導入した`cloudflared`が必要。`cloudflared`はこのflakeには含まれない。
- 公開先: APIは`https://api.example.com`、Webは`https://irodori-web.<アカウントのサブドメイン>.workers.dev`など。以下の例は実環境の値に置き換える。

Mac上でリリースと永続データを分け、以下を以降のターミナルごとに設定する。

```sh
export IRODORI_ROOT="$HOME/Library/Application Support/Irodori/releases/<リリース名>/irodori-interface"
export IRODORI_DATA="$HOME/Library/Application Support/Irodori/data"
export IRODORI_MODELS="$HOME/Library/Application Support/Irodori/models"
export IRODORI_TUNNEL_CONFIG="$HOME/.cloudflared/irodori.yml"
export IRODORI_API_HOST="api.example.com"
export IRODORI_WEB_ORIGIN="https://irodori-web.<アカウントのサブドメイン>.workers.dev"
```

`IRODORI_MODELS`は`manifest.json`を置くディレクトリ。重み本体はHugging Faceキャッシュに保存されるため、モデル準備と常駐実行は同じmacOSユーザーで行う。

## 2. リリースとモデルを準備する

対象タグのCI成功を確認し、GitHub Releasesから`irodori-interface-darwin-arm64.tar.gz`と`SHA256SUMS`を取得する。`shasum -a 256 irodori-interface-darwin-arm64.tar.gz`のハッシュが`SHA256SUMS`と一致することを確認し、新しいリリース用ディレクトリへ展開する。展開された`irodori-interface`を`IRODORI_ROOT`に合わせる。既存リリースへ上書きしない。

```sh
umask 077
mkdir -p "$IRODORI_DATA/logs" "$IRODORI_MODELS"
chmod 700 "$IRODORI_DATA" "$IRODORI_DATA/logs" "$IRODORI_MODELS"
cd "$IRODORI_ROOT"
nix develop
uv sync --locked --extra inference
uv run --locked --extra inference python scripts/prepare_models.py --models "$IRODORI_MODELS"
uv run --locked --extra inference python -m irodori_worker --check-imports
```

取得済みキャッシュだけを使う場合は`prepare_models.py`に`--local-files-only`を付ける。`--check-imports`は依存のimport確認であり、モデルのロードや生成の成功確認ではない。

## 3. workerとAPIを手動起動する

先にworkerを起動する。以降の`uv`コマンドはリリースの`nix develop`内で実行する。

```sh
uv run --locked --extra inference python -m irodori_worker \
  --socket "$IRODORI_DATA/worker.sock" --data-dir "$IRODORI_DATA" \
  --models "$IRODORI_MODELS"
```

別ターミナルで同じ配置変数を設定し、APIを起動する。

```sh
cd "$IRODORI_ROOT"
nix develop
./bin/irodori serve --listen 127.0.0.1:8080 \
  --data-dir "$IRODORI_DATA" --socket "$IRODORI_DATA/worker.sock" \
  --authority "$IRODORI_API_HOST" --cors-origins "$IRODORI_WEB_ORIGIN"
```

workerとAPIには同じ絶対`data-dir`とsocketを渡す。`--authority`は公開APIのホスト名（標準以外のポートを使う場合はポート込み）、`--cors-origins`はWebのscheme・host・portを含むオリジン。Webを使わない場合はCORS指定を省略する。

## 4. Tunnelを設定してAPIを公開する

新規Tunnelの場合は、次のコマンドでログイン・作成する。既存Tunnelを使う場合はそのUUIDと認証ファイルを使う。

```sh
cloudflared tunnel login
cloudflared tunnel create irodori
cp "$IRODORI_ROOT/deploy/cloudflared.yml.example" "$IRODORI_TUNNEL_CONFIG"
```

コピーしたYAMLの`tunnel`を作成されたUUID、`credentials-file`をその認証JSONの絶対パス、`ingress[0].hostname`を`IRODORI_API_HOST`の値へ変更する。転送先は`http://127.0.0.1:8080`のままにする。`originRequest.httpHostHeader`でHostをlocalhostに上書きすると署名検証に失敗する。

```sh
chmod 600 "$IRODORI_TUNNEL_CONFIG"
cloudflared tunnel route dns <TunnelのUUID> "$IRODORI_API_HOST"
cloudflared tunnel --config "$IRODORI_TUNNEL_CONFIG" run
```

`route dns`は公開DNSレコードを作成する。手順の詳細は[Cloudflareのローカル管理Tunnel手順](https://developers.cloudflare.com/tunnel/features/locally-managed-tunnels/create-local-tunnel/)を参照。

## 5. 呼び出し元の鍵を登録して疎通確認する

秘密鍵は呼び出し元PCで生成し、公開鍵だけをMacへ渡す。[READMEの鍵生成例](../README.md#鍵と呼び出し)を参照。Macでは次を実行する。

```sh
"$IRODORI_ROOT/bin/irodori" keys add --data-dir "$IRODORI_DATA" \
  --id laptop --name Laptop --public /絶対パス/irodori-public.pem
"$IRODORI_ROOT/bin/irodori" keys list --data-dir "$IRODORI_DATA"
```

以下のCLI例は、呼び出し元もApple Silicon Macを使う場合。手順2と同じリリース成果物を呼び出し元で検証・展開し、展開先の`irodori-interface`ディレクトリで公開URLへ署名付きリクエストを送る。他OSの呼び出し元では、そのOS向けのCLIを別途ビルドする必要がある。

```sh
./bin/irodori request --url https://api.example.com/characters \
  --key-id laptop --private /絶対パス/irodori-private.pem
curl -i https://api.example.com/characters
```

前者は一覧を取得でき、後者は未認証として拒否されることを確認する。続いて[API契約](api-contract.md)と[READMEの生成例](../README.md#鍵と呼び出し)に従い、有効な参照WAVとcaptionでキャラクターを登録し、署名付き生成→`status_url`のポーリング→`audio_url`の取得を確認する。

workerの`/health`だけではモデル準備完了と判断しない。初回ロードには時間がかかる。別PCから4設定（[技術検証](technical-validation.md)参照）の生成・聴取と、失効・取得期限・障害時の挙動も確認する。

## 6. Web UIをCloudflare Workersへ配備する

```sh
cd "$IRODORI_ROOT"
nix develop
npm --prefix web ci
```

`web/.env`を用意する。既存ファイルがあれば上書きせず、次の2値を設定する。

```dotenv
PUBLIC_API_BASE_URL=https://api.example.com
PUBLIC_WEB_ORIGIN=https://irodori-web.<アカウントのサブドメイン>.workers.dev
```

パス・query・認証情報は含めない。両方ともビルド時に埋め込まれ、APIのオリジンはCSPにも反映される。URL変更時は再ビルド・再配備が必要。`web/wrangler.jsonc`の`name`（既定`irodori-web`）とCloudflareアカウントのWorkersサブドメインからWebの公開URLを確認し、APIのCORS設定と揃える。

```sh
npm --prefix web run check
cd web
npx wrangler login
npx wrangler whoami
npm run build
npx wrangler deploy
```

ビルドはWebのみを対象とする。認証済みなら`login`は省略できる。配備先アカウントを`whoami`で確認する。[Wrangler認証](https://developers.cloudflare.com/workers/wrangler/commands/general/)・[deploy](https://developers.cloudflare.com/workers/wrangler/commands/workers/)も参照。

表示された公開URLが設定値と一致することを確認し、HTTPSでWebを開く。設定画面に登録済み鍵IDとPKCS#8秘密鍵を読み込み、一覧・参照音声・生成済み音声を確認する。「生成音声」画面から音声生成をリクエストし、生成状態を確認できる。秘密鍵はブラウザーのlocalStorageへ保存されるため、利用端末とブラウザープロファイルを限定する。

独自ドメインを使う場合はCloudflareでWorkerのカスタムドメインを設定し、`PUBLIC_WEB_ORIGIN`とAPIの`--cors-origins`を更新してWebを再ビルド・再配備、APIを再起動する。

## 7. LaunchAgentで常駐化する

手動疎通が完了したらworker・API・Tunnelを停止し、`deploy/launchd/*.plist.example`を`~/Library/LaunchAgents/`へ`.example`を外してコピーする。同名の既存設定があれば更新前に退避する。全プレースホルダーを実値に置き換える。環境変数や`~`はplist内で展開されないため、絶対パスを書く。

| プレースホルダー | 設定値 |
| --- | --- |
| `@ROOT@` | `IRODORI_ROOT` |
| `@DATA@` | `IRODORI_DATA` |
| `@MODELS@` | `IRODORI_MODELS`（manifestを置くディレクトリ） |
| `@NIX@` | Nix実行ファイルの絶対パス。このMacでは`/run/current-system/sw/bin/nix`。シェル関数やaliasを含めない |
| `@AUTHORITY@` | `IRODORI_API_HOST` |
| `@WEB_ORIGINS@` | `IRODORI_WEB_ORIGIN`。複数はカンマ区切り、Webなしなら空文字 |
| `@CLOUDFLARED@` | `command -v cloudflared`で得た絶対パス |
| `@TUNNEL_CONFIG@` | `IRODORI_TUNNEL_CONFIG` |

パスに`&`などXMLの特殊文字がある場合はエスケープする。ログ先`data/logs`の作成を済ませ、ログのローテーションと空き容量監視を用意する。入力・音声・秘密鍵をログへ追加しない。

APIはビルド済みバイナリを直接起動する。workerのNix環境はGit checkoutのリリース元、またはsocket等を含まない展開済みリリースを参照する。稼働中のdataを含むディレクトリを`path:`で指定すると、socketの取り込みに失敗する。

```sh
plutil -lint "$HOME/Library/LaunchAgents/local.irodori.worker.plist" \
  "$HOME/Library/LaunchAgents/local.irodori.api.plist" \
  "$HOME/Library/LaunchAgents/local.irodori.cloudflared.plist"
launchctl bootstrap "gui/$(id -u)" "$HOME/Library/LaunchAgents/local.irodori.worker.plist"
launchctl bootstrap "gui/$(id -u)" "$HOME/Library/LaunchAgents/local.irodori.api.plist"
launchctl bootstrap "gui/$(id -u)" "$HOME/Library/LaunchAgents/local.irodori.cloudflared.plist"
launchctl print "gui/$(id -u)/local.irodori.api"
```

各ログと署名付き生成で起動を確認する。LaunchAgentはログインセッションで動くため、Mac再起動後のログインとスリープ無効の運用も確認する。workerの設定例はオフライン動作を指定しているため、常駐化前にモデル取得を完了しておく。

## 8. 更新・停止・復旧

更新時は[運用手順の更新と復旧](operations.md#更新と復旧)に従い、新リリース準備→新規受付停止→API/worker停止→SQLiteバックアップ→設定切り替え→起動・生成確認の順に進める。

LaunchAgentを停止するときは、再起動を防ぐため`bootout`を使う。

```sh
launchctl bootout "gui/$(id -u)/local.irodori.cloudflared"
launchctl bootout "gui/$(id -u)/local.irodori.api"
launchctl bootout "gui/$(id -u)/local.irodori.worker"
```

再開時は手順7の順で`bootstrap`する。更新で配置が変わったらplistの`@ROOT@`相当箇所も更新する。問題があれば停止して前リリースへ戻し、スキーマ変更を伴う場合はDB互換性とバックアップ復元を確認する。Webも対応するリリースの設定でビルド・配備し直す。
