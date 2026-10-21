import type { Api } from './api';
/** 一つの再生セッションが取得とBlob URLを所有する。 */
export class AudioSession {
  private controller?: AbortController;
  private url?: string;
  private stop?: () => void;
  clear() {
    this.controller?.abort();
    this.controller = undefined;
    this.stop?.();
    this.stop = undefined;
    if (this.url) URL.revokeObjectURL(this.url);
    this.url = undefined;
  }
  async load(api: Api, path: string, stop: () => void): Promise<string | null> {
    this.clear();
    const controller = new AbortController();
    this.controller = controller;
    this.stop = stop;
    try {
      const response = await api.request(path, 'GET', undefined, controller.signal);
      const blob = await response.blob();
      if (controller.signal.aborted) return null;
      this.url = URL.createObjectURL(blob);
      return this.url;
    } catch (error) {
      if (controller.signal.aborted) return null;
      throw error;
    }
  }
}
