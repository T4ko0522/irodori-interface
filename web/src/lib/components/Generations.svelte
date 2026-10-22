<script lang="ts">
  import { onMount, onDestroy } from "svelte";
  import { Button } from "#lib/components/ui/button/index.ts";
  import {
    Api,
    canPlay,
    type Generation,
    type GenerationPage,
  } from "#lib/api.ts";
  import Generate from "#lib/components/Generate.svelte";
  import { AudioSession } from "#lib/audio.ts";
  let { api }: { api: Api } = $props();
  let items = $state<Generation[]>([]);
  let cursor = $state("");
  let busy = $state(false);
  let error = $state("");
  let audioUrl = $state("");
  let selected = $state("");
  let loadingAudio = $state("");
  let now = $state(Date.now());
  let player = $state<HTMLAudioElement>();
  const audio = new AudioSession();
  const controller = new AbortController();
  let loadSequence = 0;
  async function load(more = false) {
    const sequence = ++loadSequence;
    busy = true;
    error = "";
    try {
      const page = await api.json<GenerationPage>(
        `/generations?limit=20${more && cursor ? `&cursor=${encodeURIComponent(cursor)}` : ""}`,
        "GET",
        undefined,
        controller.signal,
      );
      if (controller.signal.aborted || sequence !== loadSequence) return;
      items = more
        ? [
            ...items,
            ...page.items.filter(
              (item) => !items.some((old) => old.id === item.id),
            ),
          ]
        : page.items;
      cursor = page.next_cursor || "";
    } catch (e) {
      if (!controller.signal.aborted && sequence === loadSequence)
        error =
          e instanceof Error ? e.message : "音声一覧を取得できませんでした。";
    } finally {
      if (sequence === loadSequence) busy = false;
    }
  }
  async function play(item: Generation) {
    error = "";
    loadingAudio = item.id;
    audioUrl = "";
    selected = "";
    try {
      const url = await audio.load(
        api,
        `/generations/${encodeURIComponent(item.id)}/audio`,
        () => player?.pause(),
      );
      if (url) {
        audioUrl = url;
        selected = item.id;
      }
    } catch (e) {
      error = e instanceof Error ? e.message : "音声を取得できませんでした。";
    } finally {
      if (loadingAudio === item.id) loadingAudio = "";
    }
  }
  onMount(() => {
    void load();
    const timer = setInterval(() => (now = Date.now()), 1000);
    return () => clearInterval(timer);
  });
  onDestroy(() => {
    controller.abort();
    audio.clear();
  });
</script>

<div class="toolbar">
  <div>
    <h1>生成音声</h1>
    <p class="muted">完成した音声を、必要なときに聴く。</p>
  </div>
  <Button variant="outline" onclick={() => load()} disabled={busy}
    >一覧を更新</Button
  >
</div>
{#if error}
  <p class="error" role="alert">
    {error}
  </p>
{/if}
<Generate
  {api}
  oncomplete={() => {
    void load();
  }}
/>
<section class="panel">
  <div class="list">
    {#each items as item (item.id)}
      <article class="row">
        <h2>
          {item.character_name}
          <span class="badge">
            {item.style_name}
          </span>
        </h2>
        <p>
          {item.text}
        </p>
        <div class="metadata">
          <span>生成元の鍵ID: {item.key_id}</span>
          <span
            >完了 {new Date(item.completed_at).toLocaleString("ja-JP")}
          </span>
          <span>期限 {new Date(item.expires_at).toLocaleString("ja-JP")} </span>
        </div>
        <div class="actions">
          {#if canPlay(item, now)}
            <Button
              size="sm"
              variant="outline"
              onclick={() => play(item)}
              disabled={loadingAudio === item.id}
            >
              {loadingAudio === item.id ? "取得中…" : "音声を読み込む"}
            </Button>
          {:else}
            <span class="danger">期限切れ・再生不可</span>
          {/if}
        </div>
        {#if selected === item.id && audioUrl}
          <audio
            class="audio"
            bind:this={player}
            controls
            autoplay
            src={audioUrl}
          >
            <track kind="captions" />
          </audio>
        {/if}
      </article>
    {/each}
  </div>
  {#if busy}
    <p role="status">音声一覧を読み込み中…</p>
  {:else if items.length === 0}
    <p class="empty">完成した音声はまだありません。</p>
  {/if}
  {#if cursor}
    <div class="actions">
      <Button variant="outline" onclick={() => load(true)} disabled={busy}
        >さらに読み込む</Button
      >
    </div>
  {/if}
</section>
