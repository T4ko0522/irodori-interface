import { Api } from './api';
export type GenerationInput = {
  text: string;
  character_id: string;
  style_id?: string;
  max_seconds: number;
  steps: number;
};
export type GenerationJob = {
  id: string;
  state: 'queued' | 'running' | 'succeeded' | 'failed' | 'cancelled';
  error_code?: string;
};
function parseJob(value: unknown): GenerationJob {
  if (
    !value ||
    typeof value !== 'object' ||
    !('id' in value) ||
    typeof value.id !== 'string' ||
    !value.id ||
    !('state' in value) ||
    typeof value.state !== 'string' ||
    !['queued', 'running', 'succeeded', 'failed', 'cancelled'].includes(value.state) ||
    ('error_code' in value && typeof value.error_code !== 'string')
  ) {
    throw new Error('生成リクエストの応答を確認できません。再試行してください。');
  }
  return value as GenerationJob;
}
export class GenerationRequest {
  private readonly retries = new Map<string, string>();
  constructor(private readonly api: Api) {}
  async submit(input: GenerationInput, signal?: AbortSignal): Promise<GenerationJob> {
    if (!input.text.trim() || [...input.text].length > 1000) {
      throw new Error('テキストは空白のみを避け、1〜1000文字で入力してください。');
    }
    if (!input.character_id) throw new Error('キャラクターを選択してください。');
    if (!Number.isInteger(input.max_seconds) || input.max_seconds < 1 || input.max_seconds > 120) {
      throw new Error('最大音声長は1〜120秒の整数で入力してください。');
    }
    if (![4, 8, 16].includes(input.steps)) {
      throw new Error('生成ステップ数は4・8・16から選択してください。');
    }
    const body = JSON.stringify(input);
    const key = this.retries.get(body) ?? crypto.randomUUID();
    this.retries.set(body, key);
    const job = parseJob(
      await this.api.json<unknown>('/generations', 'POST', input, signal, {
        idempotencyKey: key,
      }),
    );
    this.retries.delete(body);
    return job;
  }
  async refresh(id: string, signal?: AbortSignal): Promise<GenerationJob> {
    return parseJob(
      await this.api.json<unknown>(
        `/generations/${encodeURIComponent(id)}`,
        'GET',
        undefined,
        signal,
      ),
    );
  }
}
