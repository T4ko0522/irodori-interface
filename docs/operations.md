# ローカル運用と公開準備

初回配備・Tunnel/DNS・Web配備・LaunchAgentの登録と停止は[デプロイ手順](deployment.md)を参照。設定例は未適用で、外部PCからの疎通も未検証。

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

## Web UIの運用

公開オリジン・APIのCORS・ビルドと配備は[デプロイ手順](deployment.md#6-web-uiをcloudflare-workersへ配備する)を参照。

ローカルではAPIのauthorityを `localhost:8080`、CORSを `http://localhost:5173`、WebのAPI接続先を `http://localhost:8080` に揃える。ブラウザーのWeb CryptoにはHTTPSまたはlocalhostの安全なコンテキストが必要。

設定画面で秘密鍵を差し替え、ブラウザー内の保存済み鍵を削除できる。削除はサーバーでの失効ではない。紛失・漏洩時は既存の `irodori keys revoke` を使う。認証失敗と通信失敗では保存済み鍵を自動削除しない。全有効鍵でプリセットと生成音声を共有する。

参照音声の差し替え・キャラクター削除でも、受付済みジョブの参照ファイルを保持する。未使用参照のGCは提供せず、生成音声の6時間GCには含めない。

Web拡張では、変更対象のGo 3パッケージをrace検出付きで検証し、ブラウザー用Web Crypto署名を実際のGo認証へ渡して互換性と改ざん・再利用・失効拒否を確認する。Webはロジックテスト、型検査、lint、整形、Workersビルドで検証する。UI・ブラウザーテストはユーザー指定により実施しない。公開環境での通信・人間による音質評価は未検証。
