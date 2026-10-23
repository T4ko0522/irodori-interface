# API 契約

呼び出し元は管理CLI、Web UIまたは自作クライアント。鍵の権限で操作と生成音声の閲覧範囲を制限する。以下の初期上限を採用した。負荷試験・聴取を踏まえた調整は今後の判断事項とする。

## 共通

- 計画書のパスをそのまま使用し、公開時はHTTPS。Goはループバックで待機する。
- JSONはUTF-8 / snake_case。JSON操作では `Content-Type: application/json` を送る。未知フィールド、複数JSON値を拒否する。整数型に復号できない数値（seedのint64表現範囲超過を含む）は400、型の範囲内での値制約違反は422。PATCHの省略・nullは変更なし。
- 時刻はUTCのRFC3339。IDはサーバー生成の不透明文字列。
- エラーは `{"code":"invalid_steps","message":"invalid_steps"}`。messageを分岐に使わない。
- 主な失敗: 400=JSON・cursor・冪等キー不正、401=認証、403=権限不足、404=不存在、409=状態・冪等性競合、410=期限切れ、422=入力制約、429=待機キュー満杯、503=ワーカー使用不可、500=永続化失敗。
- 正常応答も含め `Cache-Control: no-store`。音声にも同じ認証を適用する。
- 本文は最大667,666,668バイト（Base64化とJSONの分を含む）。参照音声合計は復号後500 MB（500,000,000バイト）。テキスト等を通常ログへ記録しない。

## 署名プロファイル

[RFC 9421](https://www.rfc-editor.org/rfc/rfc9421.html) のEd25519、[RFC 9530](https://www.rfc-editor.org/rfc/rfc9530.html) のContent-Digestを使用する。実装は本プロファイルのcanonical Structured Fields表現だけを受け付ける。一般的なHTTP署名のすべての形式に対応するものではない。付属CLIの `request` が署名を生成する。

署名対象を次の順にする。

1. `@method`, `@authority`, `@path`, `@query`, `content-digest`
2. 本文が非空なら `content-type`
3. `POST /generations` なら `idempotency-key`（ルーターが解釈する復号済みパスで判定）

`@path`は送信時のescaped path、`@query`は先頭の `?` と未加工のquery。queryなしも `?`。`@authority`はHTTP Hostに一致し、サーバーの `--authority` とも完全一致させる。Forwarded/X-Forwarded-*からauthorityを作らない。Tunnelを構成する際は外部Hostを保持する。

本文が空でもSHA-256ダイジェストが必要。署名のラベルは `sig1`、algorithmは `ed25519`。署名パラメータの順は任意だが重複・未知パラメータは拒否する。Structured Fieldsライブラリのcanonical再出力と一致する表記のみ受理する。

```http
Content-Digest: sha-256=:BASE64_OF_SHA256_RAW_BODY:
Signature-Input: sig1=("@method" "@authority" "@path" "@query" "content-digest" "content-type" "idempotency-key");created=UNIX;expires=UNIX;nonce="RANDOM";keyid="laptop";alg="ed25519"
Signature: sig1=:BASE64_ED25519_SIGNATURE:
```

上記はプレースホルダー表記。署名ベースの各行は `"component": value`、最後は `"@signature-params": (covered components);parameters`、改行はLF、末尾LFなし。

- `created` は現在から300秒以内の過去、未来は30秒まで。`expires > now`、`0 < expires-created <= 300秒`。
- nonceは22〜128文字の可視ASCII。CLIは192 bit乱数を使用する。同じ鍵のnonceは有効期限まで原子的に一度だけ受理する。
- 複数値の署名関連ヘッダー、非canonical表現、未知鍵・失効鍵は拒否。鍵IDは1〜100文字の可視ASCIIで引用符・逆斜線不可。
- 鍵管理はローカルCLIのみ。秘密鍵は呼び出し元に置く。CLIはPKCS8秘密鍵 / PKIX公開鍵のPEMを使用する。

## 鍵の権限

鍵のroleは `admin`（管理用）または `generation`（音声生成専用）。既存の鍵は `admin` に移行する。ローカルCLIの `keys add --role generation` で生成専用鍵を登録でき、role省略時は `admin`。`keys list` はroleも返す。

`GET /me` は署名認証した鍵の `{"key_id":"laptop","role":"admin"}` を200で返す。

| 操作 | admin | generation |
| --- | --- | --- |
| キャラクター・スタイルの一覧と詳細 | 可 | 可 |
| プリセットの作成・変更・削除、参照音声の一覧と取得 | 可 | 不可 |
| 音声生成のリクエスト | 可 | 可 |
| 生成音声の一覧・状態・音声取得 | 全鍵の生成 | 自分の鍵による生成のみ |
| 待機中キャンセル | 可 | 不可 |

権限のない操作は403 `forbidden`。生成専用鍵による他鍵の生成ジョブの状態・音声取得は404 `not_found` とし、存在を明かさない。管理用鍵は全鍵の生成情報と生成元の `key_id` を取得できる。

## プリセット

| 操作 | パス | 成功 |
| --- | --- | --- |
| 作成・一覧 | `POST /characters` / `GET /characters` | 201 / 200 |
| 取得・編集・削除 | `/characters/{id}` のGET / PATCH / DELETE | 200 / 200 / 204 |
| スタイル作成・一覧 | `/characters/{id}/styles` のPOST / GET | 201 / 200 |
| スタイル取得・編集・削除 | `/characters/{id}/styles/{style_id}` のGET / PATCH / DELETE | 200 / 200 / 204 |

キャラクター作成:

```json
{"name":"案内役","description":"日本語の案内","caption":"落ち着いた自然な声で話す。","references":[{"wav_base64":"BASE64_WAV"}]}
```

- nameは1〜100文字、descriptionは0〜2000文字、captionは1〜2000文字。空白だけのtext/captionはワーカーが拒否する。
- WAVはRIFF PCM16、mono/stereo、8〜48 kHz、1〜4本、合計500 MB以下。音声の長さに上下限は設けず、空音声は拒否する。ファイル名やURLを公開APIから渡せない。
- 参照前処理とtoken検証が成功してから作成。作成時にcaptionから名前 `default` のスタイルを作り、`default_style_id` を設定する。
- 応答は `id,name,description,default_style_id`。一覧は配列。スタイルは `id,character_id,name,caption`。
- PATCHキャラクターは `name,description,default_style_id`、PATCHスタイルは `name,caption`。スタイル作成は `name,caption` 必須。
- 参照素材は後述の一式置換で更新する。所属が違う既定スタイルは422、既定スタイルの削除は409。
- 削除後も受付済みジョブはsnapshotで実行する。削除済みキャラクターの参照・特徴量キャッシュの自動回収は未実装。

## 生成

```json
{"text":"こんにちは。","character_id":"CHARACTER_ID","style_id":"STYLE_ID","model":"small-mf","steps":8,"max_seconds":30,"seed":42}
```

`POST /generations` は202と `Location: /generations/{id}`、ジョブ表現を返す。

- 必須はtext、character_id。textは1〜1000文字。正規化後の本文がモデルtoken上限を超える場合は自動分割して生成し、音声を結合する。captionは分割せずtoken上限を検証する。
- style_id省略時はキャラクターの既定スタイル。モデル省略時は `small-mf`、steps省略時はMF=8 / Small=40。MFは4/8/16、Smallは40のみ。
- max_secondsは1〜120の整数（秒）、省略時は30。文章から自動予測する音声長の上限で、指定秒数に固定するものではない。分割時は結合後の合計時間にも適用し、超過時は途中で切り捨てず失敗する。範囲外は422 `invalid_max_seconds`、小数や文字列は400 `invalid_json`。
- seedは0〜2^63-1。省略時に乱数を決定して記録する。captionと参照・キャラクター/スタイル名・モデル設定を受付時に固定する。
- 初期待機上限16件（`--queue-limit`で変更可）、同時推論1件。ワーカー呼び出し上限300秒。モデル切り替えは旧runtimeを解放してからロードする。
- `Idempotency-Key` は1〜128文字の可視ASCII。鍵IDと操作の範囲で24時間保持し、同じraw本文なら同じjobを202で返す。異なる本文は409。jobがGC済みなら410。同じ内容でもJSON表記が異なれば別本文と扱う。
- 受付時のワーカー入力エラーは422と具体的code（`caption_token_limit`、`text_token_limit`、`invalid_normalized_text`、`invalid_audio`）を返す。生成後の合計時間超過はジョブの `error_code: audio_duration_limit`、推論失敗は `inference_failed` となる。未知・不正なワーカー応答は汎用codeへ置き換え、メッセージや内部パスは公開しない。
- 通信失敗・503・429は待機して再試行できる。再送時は新しいnonceと署名、同じ冪等キー・本文を使用する。指数バックオフを用い、状態確認は2秒以上空ける。

| 操作 | パス | 成功・制約 |
| --- | --- | --- |
| 状態取得 | `GET /generations/{id}` | 200、全状態 |
| 待機中キャンセル | `POST /generations/{id}/cancellations` | 200、空本文か `{}`。queued以外409 |
| 音声取得 | `GET /generations/{id}/audio` | 200 audio/wav、成功前409、期限到達410、GC後404 |
| 音声一覧 | `GET /generations?limit=20&cursor=...` | 200、成功かつファイルが残るjobのみ |

状態遷移は `queued → running → succeeded/failed` または `queued → cancelled`。再起動時はqueuedを復旧し、runningは `interrupted` のfailedとする。実行中キャンセルは対応しない。

ジョブ表現には `id,state,text,character_id,character_name,style_id,style_name,model,steps,max_seconds,seed,key_id,created_at,completed_at?,expires_at?,error_code?,downloadable,status_url,audio_url?` がある。管理用鍵は全ジョブ、生成専用鍵は自分の鍵によるジョブだけをtextと生成元のkey_idを含めて読める。

成功時は完了から6時間、失敗・キャンセルも終了から6時間保持。期限到達時点で音声を拒否し、起動時・60秒ごとのGCで音声→記録の順に削除する。削除失敗は再試行する。開始済みのダウンロードはファイルを開いた時点の期限判定で続行する。

一覧は `{"items":[...],"next_cursor":"..."}`。鍵の閲覧範囲で絞り込んだ後、完了時刻降順、同時刻はID降順。limitは1〜100（既定20）。cursorは不透明としてそのまま渡す。期限切れもGC前なら含め、`downloadable:false` としaudio_urlを返さない。次ページ取得までにGCされる場合があり、一覧はsnapshotではない。

## WebクライアントとCORS

- `serve --cors-origins https://web.example.com,http://localhost:5173` で許可オリジンをカンマ区切り指定する。既定は空（CORS無効）。scheme・host・portの完全一致で判定し、ワイルドカード、パス付きURL、`null` は設定不可。
- 許可メソッドは `GET, POST, PATCH, PUT, DELETE`。許可要求ヘッダーは `Content-Type, Content-Digest, Signature-Input, Signature, Idempotency-Key`。公開応答ヘッダーは `Location`。Cookieは使用せず、`Access-Control-Allow-Credentials` は付与しない。
- 許可Originの有効なプリフライトは署名認証前に204を返す。未許可Origin・メソッド・ヘッダーのプリフライトは403。実要求は署名認証を必須とし、許可Originには認証失敗も含め `Access-Control-Allow-Origin` と `Vary: Origin` を返す。OriginなしのCLI要求は従来どおり処理する。
- ブラウザーはPKCS#8 PEMのDERを `crypto.subtle.importKey("pkcs8", ..., "Ed25519", false, ["sign"])` で読み込む。本文は送信するUTF-8バイト列をSHA-256、base64はパディングあり標準base64とする。GET/DELETEも空本文のdigestを付与する。
- `Signature-Input` は上記のコンポーネント順に従い、パラメータを `created;expires;nonce;keyid;alg` の順で構成する。時刻は整数秒、期限は作成から300秒、nonceは24乱数バイトのパディングなしbase64url。鍵IDとnonceの引用符・逆斜線を許可しない。
- URLは `new URL` が生成する送信先の `host`、`pathname`、`search || "?"` を使う。本文がある場合は `Content-Type: application/json`。署名ベースをUTF-8にしてEd25519で署名し、`Signature: sig1=:BASE64:` を送る。リダイレクトは追従しない。

## 参照音声

すべて管理用鍵の署名認証必須。参照IDは不透明として扱い、サーバーのパスを返さない。

| 操作 | パス | 成功 |
| --- | --- | --- |
| 一覧 | `GET /characters/{id}/references` | 200、配列 |
| 個別音声 | `GET /characters/{id}/references/{reference_id}/audio` | 200 audio/wav |
| 一式置換 | `PUT /characters/{id}/references` | 200、新しい一覧 |
| 追加 | `POST /characters/{id}/references` | 201、追加後の一覧 |
| 個別削除 | `DELETE /characters/{id}/references/{reference_id}` | 200、残った一覧 |
| トリミング置換 | `PATCH /characters/{id}/references/{reference_id}` | 200、更新後の一覧 |

一覧項目は `{"id":"OPAQUE_ID","audio_url":"/characters/CHARACTER_ID/references/OPAQUE_ID/audio"}`。作成時の入力順で返す。PUT本文は `{"references":[{"wav_base64":"BASE64_WAV"}]}`。省略・null・空配列は422。作成と同じWAV形式・件数・容量・時間制限を適用する。

POST本文はPUTと同じ形式で、追加分だけを送信する。既存音声の再アップロードは不要。既存のID・順序・ファイルを維持し、入力順で末尾に追加する。追加分の省略・null・空配列、追加後の合計4本超過または既存分を含む500,000,000 bytes超過は422 `invalid_reference`。既存分と追加分を合わせてワーカー検証する。

DELETEは最後の1本を削除できず、409 `last_reference` を返す。残った参照のIDと順序を維持する。

PATCH本文は `{"start_seconds":0.5,"end_seconds":2.0}`。両方とも必須の数値で、`0 ≤ start_seconds < end_seconds ≤ 元音声の長さ` とする。省略・null・範囲外・切り出し結果が1フレーム未満なら422 `invalid_reference`。開始・終了をそれぞれ直前のPCMフレーム境界へ切り下げ（終了が元音声の長さなら最終フレームまで含む）、サーバーがPCM16 WAVを切り出す。音声のアップロードは不要。サンプルレートとチャンネル数を維持し、付随メタデータは除去する。選択した参照だけを新しいIDへ置き換え、他の参照のIDと順序を維持する。

POST/PUT/PATCHは入力とワーカーによる参照前処理の検証、新規ファイル保存が成功してから参照先を一括更新する。不正WAVは422 `invalid_reference`、ワーカー検証は422または503 `worker_validation_failed`、保存・更新失敗は500 `storage_error`。失敗時は元の参照先を維持し、新規ファイルを片付ける。不存在のキャラクター・現在の一覧にない参照IDは404 `not_found`。

POST/PUT/PATCHの検証中に参照一覧が変更された場合は409 `reference_conflict` とし、現在の一覧を維持する。クライアントは一覧を取得し直してから操作する。削除・置換された参照の以前の取得URLは404となる。受付済みジョブは受付時の参照ファイルを使い続け、新規ジョブは更新後の参照を使う。差し替え・個別削除・キャラクター削除では元ファイルを削除せず、参照ファイルのGCは行わない。
