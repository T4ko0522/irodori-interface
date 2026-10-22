<script lang="ts">
  import { onMount, onDestroy } from "svelte";
  import { Api } from "#lib/api.ts";
  import { storageKey } from "#lib/auth.ts";
  import { KeySession } from "#lib/key-session.ts";
  import Connection from "#lib/components/Connection.svelte";
  import Presets from "#lib/components/Presets.svelte";
  import Generations from "#lib/components/Generations.svelte";
  let saved = $state(false);
  let api = $state<Api | null>(null);
  let view = $state("characters");
  let restoring = $state(true);
  let error = $state("");
  let presetBusy = $state(false);
  const apiOrigin =
    import.meta.env.PUBLIC_API_BASE_URL || "http://localhost:8080";
  function connect(connected: Api) {
    saved = true;
    api = connected;
    view = connected.role === "generation" ? "generations" : "characters";
    error = "";
  }
  let session: KeySession;
  onMount(() => {
    let verifiedApi: Api | null = null;
    session = new KeySession(localStorage, async (key, signal) => {
      const connected = await Api.connect(apiOrigin, key, signal);
      if (!signal.aborted) verifiedApi = connected;
    });
    void (async () => {
      try {
        saved = localStorage.getItem(storageKey) !== null;
        const key = await session.restore();
        if (key && verifiedApi) connect(verifiedApi);
      } catch (e) {
        error =
          e instanceof Error ? e.message : "保存済み鍵を復元できませんでした。";
      } finally {
        restoring = false;
      }
    })();
  });
  onDestroy(() => session?.cancel());
</script>

<svelte:head>
  <title>Irodori — 音声ライブラリ</title>
  <meta name="description" content="キャラクターと音声の管理" />
</svelte:head>
<div class="shell">
  <aside class="sidebar">
    <div class="brand">irodori<span> .</span></div>
    <small>音声ライブラリ</small>
    <nav aria-label="メインナビゲーション">
      {#each [["characters", "キャラクター"], ["generations", "生成音声"], ["settings", "接続設定"]] as [id, label]}
        <button
          class:active={view === id}
          aria-current={view === id ? "page" : undefined}
          disabled={presetBusy}
          onclick={() => (view = id)}
        >
          {label}
        </button>
      {/each}
    </nav>
  </aside>
  <main class="main">
    {#if error}
      <p class="error" role="alert">
        {error}
      </p>
    {/if}
    {#if restoring}
      <p role="status">保存済みの接続を確認しています…</p>
    {:else if !api || view === "settings"}
      <Connection
        webOrigin={import.meta.env.PUBLIC_WEB_ORIGIN}
        {saved}
        {apiOrigin}
        current={api?.credential.id || ""}
        onconnect={connect}
        onforget={() => {
          saved = false;
          api = null;
          view = "settings";
          error = "";
        }}
      />
    {:else}
      {#key api}
        {#if view === "characters"}
          <Presets {api} onbusychange={(value) => (presetBusy = value)} />
        {:else}
          <Generations {api} />
        {/if}
      {/key}
    {/if}
  </main>
</div>
