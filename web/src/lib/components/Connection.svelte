<script lang="ts">
  import { onDestroy } from "svelte";
  import { Button } from "#lib/components/ui/button/index.ts";
  import { KeySession } from "#lib/key-session.ts";
  import { Api } from "#lib/api.ts";
  let {
    apiOrigin,
    webOrigin,
    current,
    saved,
    onconnect,
    onforget,
  }: {
    apiOrigin: string;
    webOrigin: string;
    current: string;
    saved: boolean;
    onconnect: (api: Api) => void;
    onforget: () => void;
  } = $props();
  let id = $state("");
  let pem = $state("");
  let busy = $state(false);
  let error = $state("");
  let success = $state("");
  let generation = 0;
  let verifiedApi: Api | null = null;
  const session = new KeySession(
    {
      getItem: (k) => localStorage.getItem(k),
      setItem: (k, v) => localStorage.setItem(k, v),
      removeItem: (k) => localStorage.removeItem(k),
    },
    async (key, signal) => {
      const connected = await Api.connect(apiOrigin, key, signal);
      if (!signal.aborted) verifiedApi = connected;
    },
  );
  function cancel() {
    generation++;
    session.cancel();
    verifiedApi = null;
    busy = false;
    id = "";
    pem = "";
    error = "";
  }
  onDestroy(cancel);
  async function connect() {
    busy = true;
    error = "";
    success = "";
    const version = ++generation;
    try {
      const key = await session.connect(id, pem);
      if (version !== generation || !key || !verifiedApi) return;
      onconnect(verifiedApi);
      pem = "";
      success = "接続を確認し、鍵を保存しました。";
    } catch (e) {
      if (version === generation)
        error = e instanceof Error ? e.message : "鍵を保存できませんでした。";
    } finally {
      if (version === generation) busy = false;
    }
  }
  async function file(event: Event) {
    const selected = (event.target as HTMLInputElement).files?.[0];
    if (selected) pem = await selected.text();
  }
  function forget() {
    if (!confirm("このブラウザーに保存した鍵を削除しますか？")) return;
    cancel();
    session.forget();
    pem = "";
    id = "";
    onforget();
    success = "このブラウザーから鍵を削除しました。";
  }
</script>

<div class="connect">
  <h1>
    {current ? "接続設定" : "音声ライブラリに接続"}
  </h1>
  <p class="subtitle">登録済みの鍵で、キャラクターと音声を管理します。</p>
  <section class="panel">
    <h2>接続情報</h2>
    <p>Web: {webOrigin}</p>
    <p>API: {apiOrigin}</p>
    <p>鍵ID: {current || "未接続"}</p>
    <p class="muted">
      秘密鍵はこのブラウザーのlocalStorageに保存します。共有端末では利用後に削除してください。鍵はサーバーへ送信しません。
    </p>
    {#if error}
      <p class="error" role="alert">
        {error}
      </p>
    {/if}
    {#if success}
      <p class="success" role="status">
        {success}
      </p>
    {/if}
    <form
      onsubmit={(e) => {
        e.preventDefault();
        void connect();
      }}
      class="fields"
    >
      <label
        >鍵ID<input
          bind:value={id}
          required
          maxlength="100"
          autocomplete="off"
          disabled={busy}
        />
      </label>
      <label
        >秘密鍵ファイル（PKCS#8 PEM）<input
          type="file"
          accept=".pem"
          onchange={file}
          disabled={busy}
        />
      </label>
      <label
        >または秘密鍵を貼り付け<textarea
          bind:value={pem}
          required
          autocomplete="off"
          spellcheck="false"
          disabled={busy}></textarea>
      </label>
      <div class="actions">
        <Button type="submit" disabled={busy}>
          {busy
            ? "接続を確認中…"
            : current
              ? "鍵を差し替える"
              : "接続して鍵を保存"}
        </Button>
        {#if current || busy}
          <Button variant="outline" onclick={cancel}>キャンセル</Button>
        {/if}
      </div>
    </form>
    {#if saved}
      <hr class="section-divider" />
      <Button variant="destructive" onclick={forget} disabled={busy}
        >保存済みの鍵を削除</Button
      >
      <p class="muted">サーバーでの鍵の失効は、管理CLIで行ってください。</p>
    {/if}
  </section>
</div>
