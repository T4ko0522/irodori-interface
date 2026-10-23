import { signRequest, type Credential } from './auth';
export type Character = { id: string; name: string; description: string; default_style_id: string };
export type Style = { id: string; character_id: string; name: string; caption: string };
export type Reference = { id: string; audio_url: string };
export type KeyRole = 'admin' | 'generation';
export type Generation = {
  id: string;
  key_id: string;
  text: string;
  character_name: string;
  style_name: string;
  completed_at: string;
  expires_at: string;
  downloadable: boolean;
};
export type GenerationPage = { items: Generation[]; next_cursor?: string };
const generationErrorMessages = new Map([
  ['caption_token_limit', 'スタイルの説明が長すぎます。説明を短くして再試行してください。'],
  ['text_token_limit', '読み上げ本文を分割できません。本文を短くするか、表記を見直してください。'],
  ['invalid_normalized_text', '読み上げできる文字がありません。本文を見直してください。'],
  [
    'audio_duration_limit',
    '生成した音声が最大音声長を超えました。上限を増やすか、本文を短くしてください。',
  ],
  ['invalid_audio', '参照音声を読み込めません。音声ファイルを確認してください。'],
  ['inference_failed', '音声生成に失敗しました。時間をおいて再試行してください。'],
  ['synthesis_failed', '音声生成に失敗しました。時間をおいて再試行してください。'],
  ['interrupted', 'サーバーの再起動により音声生成が中断されました。再度生成してください。'],
]);
export class ApiError extends Error {
  constructor(
    public status: number,
    public code: string,
  ) {
    super(
      generationErrorMessages.get(code) ??
        (code === 'last_reference'
          ? '最後の参照音声は削除できません。参照音声は最低1本必要です。'
          : code === 'reference_conflict'
            ? '参照音声が変更されました。一覧を開き直して再試行してください。'
            : status === 401
              ? '認証に失敗しました。鍵ID・登録状態・端末の時刻を確認してください。'
              : status === 403
                ? 'この鍵には操作する権限がありません。'
                : status === 404 || status === 410
                  ? '音声またはデータを取得できません。一覧を更新してください。'
                  : status === 409
                    ? '現在の状態では操作できません。既定スタイルなどの制約を確認してください。'
                    : `処理に失敗しました (${code})。`),
    );
  }
}
export class Api {
  readonly origin: string;
  private connectedRole: KeyRole = 'generation';
  get role(): KeyRole {
    return this.connectedRole;
  }
  static async connect(origin: string, credential: Credential, signal?: AbortSignal): Promise<Api> {
    const api = new Api(origin, credential);
    const identity = await api.json<unknown>('/me', 'GET', undefined, signal);
    if (
      !identity ||
      typeof identity !== 'object' ||
      !('key_id' in identity) ||
      identity.key_id !== credential.id ||
      !('role' in identity) ||
      (identity.role !== 'admin' && identity.role !== 'generation')
    ) {
      throw new Error('鍵の権限を確認できません。接続先と鍵を確認してください。');
    }
    api.connectedRole = identity.role;
    return api;
  }
  constructor(
    origin: string,
    readonly credential: Credential,
  ) {
    const url = new URL(origin);
    if (
      !['http:', 'https:'].includes(url.protocol) ||
      url.pathname !== '/' ||
      url.search ||
      url.hash ||
      url.username ||
      url.password
    )
      throw new Error('API接続先はHTTP(S)オリジンで指定してください。');
    this.origin = url.origin;
  }
  async request(
    path: string,
    method = 'GET',
    data?: unknown,
    signal?: AbortSignal,
    options?: { idempotencyKey?: string },
  ): Promise<Response> {
    const url = new URL(path, this.origin);
    if (url.origin !== this.origin) throw new Error('API接続先が一致しません。');
    const body = data instanceof Blob ? data : data === undefined ? '' : JSON.stringify(data);
    const headers = await signRequest(this.credential, url, method, body, options);
    let response: Response;
    try {
      response = await fetch(url, {
        method,
        headers,
        ...(body ? { body } : {}),
        signal,
        cache: 'no-store',
        credentials: 'omit',
        redirect: 'error',
      });
    } catch (error) {
      if (signal?.aborted) throw error;
      throw new Error('APIに接続できません。ネットワークと接続設定を確認して再試行してください。');
    }
    if (!response.ok) {
      const error = await response.json().catch(() => ({ code: 'unknown' }));
      throw new ApiError(response.status, typeof error.code === 'string' ? error.code : 'unknown');
    }
    return response;
  }
  async json<T>(
    path: string,
    method = 'GET',
    data?: unknown,
    signal?: AbortSignal,
    options?: { idempotencyKey?: string },
  ): Promise<T> {
    const response = await this.request(path, method, data, signal, options);
    return response.status === 204 ? (undefined as T) : ((await response.json()) as T);
  }
}
export const characterPath = (id: string) => `/characters/${encodeURIComponent(id)}`;
export function canPlay(item: Generation, now = Date.now()): boolean {
  return item.downloadable && Date.parse(item.expires_at) > now;
}
