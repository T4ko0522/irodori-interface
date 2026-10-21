import { importCredential, readSavedKey, storageKey, type Credential } from './auth';
/** 認証が完了した鍵だけを永続化し、キャンセル後の応答は破棄する。 */
export class KeySession {
  private controller?: AbortController;
  constructor(
    private storage: Pick<Storage, 'getItem' | 'setItem' | 'removeItem'>,
    private verify: (credential: Credential, signal: AbortSignal) => Promise<void>,
  ) {}
  cancel() {
    this.controller?.abort();
    this.controller = undefined;
  }
  private async verifyKey(id: string, pem: string, save: boolean): Promise<Credential | null> {
    this.cancel();
    const controller = new AbortController();
    this.controller = controller;
    const credential = await importCredential(id, pem);
    if (controller.signal.aborted) return null;
    await this.verify(credential, controller.signal);
    if (controller.signal.aborted) return null;
    if (save) this.storage.setItem(storageKey, JSON.stringify({ id, pem }));
    return credential;
  }
  async connect(id: string, pem: string) {
    return this.verifyKey(id, pem, true);
  }
  async restore() {
    const saved = readSavedKey(this.storage);
    return saved ? this.verifyKey(saved.id, saved.pem, false) : null;
  }
  forget() {
    this.cancel();
    this.storage.removeItem(storageKey);
  }
}
