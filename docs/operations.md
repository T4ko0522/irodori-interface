# ローカル運用と公開準備

今回の対象は技術検証・実装・ローカル検証まで。ユーザー指定によりデプロイ、Tunnel作成・DNS変更、LaunchAgentの登録、外部PCからの疎通は実施しない。設定例は未適用。

## データと準備状態

リリース用ディレクトリと永続データを分ける。Goとworkerに同じ絶対data-dirを渡し、モデルmanifestの場所も絶対パスにする。data-dirは0700、socket・鍵・生成音声は0600。Goの二重起動はdata-dirのロックで拒否する。鍵CLIは稼働中も使用できる。

| 配置 | 内容 | 保存方針 |
| --- | --- | --- |
| data/auth.sqlite | 公開鍵、失効情報、nonce | バックアップ対象。秘密鍵は含まない |
| data/api.sqlite | プリセット、ジョブ、冪等性 | 生成入力を含む。アクセスを制限 |
| data/references | 元の参照WAV | 再計算用。未使用素材も自動削除しない |
| data/cache | revision・モデル・内容ハッシュで識別した特徴量 | 再生成可能 |
| data/audio | 生成WAV | 完了から6時間で取得拒否、GCで削除 |
| models/manifest.json | 固定HF snapshotへの絶対パス | 重みを準備したユーザー/環境で作成 |

`prepare_models.py`完了後にworkerを起動する。workerの `/health` はUnix socket上のプロセス応答確認であり、モデル準備完了の保証ではない。準備完了は有効な参照とcaptionを使った `/validate` または署名付き生成で確認する。初回ロードやモデル切り替えには追加時間がかかる。

ローカルの実推論付き受け入れ確認:

```sh
nix develop
uv sync --locked --extra inference
go build -o bin/irodori ./cmd/irodori
uv run --locked --extra inference python scripts/smoke_api.py \
  --models models --reference data/probe/synthetic-reference.wav
```

参照音声は[技術検証](technical-validation.md)のプローブで生成した合成音声を使う。smokeは一時データ・テスト鍵・一時ポートで実行し、既存APIへ接続しない。4設定の生成、別鍵からの取得、冪等性、失効を確認し、data/api-smokeにWAVとreport.jsonを残す。テスト鍵・一時SQLite・プロセスは終了時に片付ける。繰り返し生成した検証WAVは通常サーバーのGC対象外なので、不要になったら手動削除する。

## 公開時に行う作業

`deploy/launchd/*.plist.example` と `deploy/cloudflared.yml.example` は設定例。`@ROOT@`=リリース配置、`@DATA@`=永続データ、`@MODELS@`=manifestの場所、`@NIX@`= `command -v nix` の絶対パス、`@AUTHORITY@`=APIホスト名、`@WEB_ORIGINS@`=許可するWebオリジンのカンマ区切り（Webを使わない場合は空文字）を実環境に置き換える。cloudflaredには別途実行ファイル・Tunnel設定・認証ファイルの絶対パスを指定する。

- LaunchAgentのログ先data/logsを作り、ログのローテーションと空き容量監視を用意する。入力・音声・秘密鍵をログへ追加しない。
- worker→API→Tunnelの順で手動起動し、モデルのvalidate、署名付き生成・取得、未認証拒否を確認する。
- Tunnelは外部Hostを保持する。`--authority`を公開ホスト名と一致させ、転送先は127.0.0.1:8080にする。
- LaunchAgentの再起動、Mac再起動後のログイン、スリープ無効の運用を確認する。LaunchAgentはログインユーザーのセッションで起動する。
- 別PCから4設定を生成・聴取し、期限・失効・障害時の挙動を確認して公開可否を判断する。

このチェックは本実装の完了条件に含めず、将来デプロイを依頼する際に実施する。

## 更新と復旧

1. 対象タグのCI成功とチェックサムを確認し、新しいリリース用ディレクトリへ展開する。タグworkflowは通常検証とmacOSのimport確認に成功した同一コミットから成果物を作る。
2. 新リリースのNix環境で `uv sync --locked --extra inference`。固定revisionの重みが増える場合は別途準備する。モデルやdataをリリース内へ移さない。
3. 新規受付を止めてAPIを停止し、workerも停止する。SQLiteは停止後にバックアップする。稼働中のDBファイルだけを単純コピーしない。
4. 新しい配置を参照する設定へ変更してworker→APIを起動し、一時テスト鍵で署名付き生成・取得を確認する。
5. 問題時は停止して前のリリースへ戻す。現時点では初期スキーマのみ。将来スキーマ変更がある更新では、DBとの互換性とバックアップ復元手順を先に確認する。

再起動ではqueuedを復旧し、runningを中断失敗として扱う。失敗・キャンセルの記録は終了から6時間でGCする。期限切れ音声はGC失敗中でも配信しない。GCの一部削除失敗は他の削除を続けて再試行する。DB書き込み障害は固定メッセージで記録し、復旧まで待機してジョブの終端状態保存を再試行する。

## 残課題と未確定事項

- 人間による日本語の聴取・音質判定は未実施。自動検査はWAVの形式・非空・有限値まで。
- 外部公開ドメイン・Tunnel・DNS・ログイン後のLaunchAgent・別PC疎通は未設定/未検証。
- 必須チェック指定、Actionsの更新PR作成権限はリポジトリ設定で確認する。
- 参照WAVと特徴量cacheの未使用判定・回収は未実装。削除済みキャラクターの素材も保持するため、容量管理が必要。ジョブや稼働プロセスが参照する素材を手動削除しない。
- 長時間負荷、長文、サーバー上限の調整、モデル切り替え時のピークメモリ、OS再起動を伴う耐久確認は未実施。初期上限はAPI契約に記載した。
- 実行中推論の即時中断、ユーザー別分離は提供しない。

## Web UIの開発・配備設定

WebはAPIと別のCloudflare Workerへ配備する。以下は設定手順であり、実デプロイ・Tunnel・DNS設定は未実施。

1. `nix develop`、`npm --prefix web ci` を実行する。
2. `web/.env.example` を `web/.env` にコピーし、`PUBLIC_API_BASE_URL` をAPIの公開オリジン（例: `https://api.example.com`）にする。パス・query・認証情報は含めない。ビルド時にAPI接続先とCSPへ反映するため、変更時は再ビルドする。
3. `PUBLIC_WEB_ORIGIN` にWebの公開オリジンを設定し、`web/wrangler.jsonc` のWorker名を決める。初回はWorkersの割当URLを使い、ドメイン決定後にCloudflareでカスタムドメインを設定する。
4. APIに `--authority api.example.com --cors-origins https://irodori-web.example.workers.dev` を設定する。独自ドメインへ切り替える際は許可Webオリジンも置き換える。複数許可する場合はカンマ区切り。Tunnelは外部Hostを保持する。
5. `npm --prefix web run check`、`npm --prefix web test`、`npm --prefix web run build` で検証する。配備の依頼を受けた際は、認証済みCloudflare環境で `cd web`、`npx wrangler deploy` を実行する。

ローカルではAPIのauthorityを `localhost:8080`、CORSを `http://localhost:5173`、WebのAPI接続先を `http://localhost:8080` に揃える。ブラウザーのWeb CryptoにはHTTPSまたはlocalhostの安全なコンテキストが必要。

設定画面で秘密鍵を差し替え、ブラウザー内の保存済み鍵を削除できる。削除はサーバーでの失効ではない。紛失・漏洩時は既存の `irodori keys revoke` を使う。認証失敗と通信失敗では保存済み鍵を自動削除しない。全有効鍵でプリセットと生成音声を共有する。

参照音声の差し替え・キャラクター削除でも、受付済みジョブの参照ファイルを保持する。未使用参照のGCは提供せず、生成音声の6時間GCには含めない。

Web拡張では、変更対象のGo 3パッケージをrace検出付きで検証し、ブラウザー用Web Crypto署名を実際のGo認証へ渡して互換性と改ざん・再利用・失効拒否を確認する。Webはロジックテスト、型検査、lint、整形、Workersビルドで検証する。UI・ブラウザーテストはユーザー指定により実施しない。公開環境での通信・人間による音質評価は未検証。
