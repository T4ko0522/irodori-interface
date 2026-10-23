<script lang="ts">
  import { onMount, onDestroy } from "svelte";
  import { Button } from "#lib/components/ui/button/index.ts";
  import {
    Api,
    ApiError,
    characterPath,
    type Character,
    type Style,
  } from "#lib/api.ts";
  import {
    GenerationRequest,
    type GenerationJob,
  } from "#lib/generation-request.ts";

  let { api, oncomplete }: { api: Api; oncomplete: () => void } = $props();
  const request = $derived(new GenerationRequest(api));
  const controller = new AbortController();
  let styleController: AbortController | undefined;
  let selection = 0;
  let characters = $state<Character[]>([]);
  let styles = $state<Style[]>([]);
  let characterId = $state("");
  let styleId = $state("");
  let text = $state("");
  let maxSeconds = $state<number | undefined>(30);
  let steps = $state(8);
  let loading = $state(true);
  let stylesLoading = $state(false);
  let submitting = $state(false);
  let refreshing = $state(false);
  let refreshCoolingDown = $state(false);
  let refreshTimer: ReturnType<typeof setTimeout> | undefined;
  let presetError = $state("");
  let error = $state("");
  let job = $state<GenerationJob | null>(null);
  const states = {
    queued: "待機中",
    running: "生成中",
    succeeded: "完了",
    failed: "失敗",
    cancelled: "キャンセル済み",
  };
  const length = $derived([...text].length);
  const valid = $derived(
    Boolean(text.trim()) &&
      length <= 1000 &&
      Boolean(characterId) &&
      styles.length > 0 &&
      maxSeconds !== undefined &&
      Number.isInteger(maxSeconds) &&
      maxSeconds >= 1 &&
      maxSeconds <= 120 &&
      [4, 8, 16].includes(steps),
  );
  const defaultStyle = $derived(
    styles.find(
      (style) =>
        style.id ===
        characters.find((character) => character.id === characterId)
          ?.default_style_id,
    ),
  );

  function report(e: unknown) {
    return e instanceof Error
      ? e.message
      : "処理に失敗しました。再試行してください。";
  }
  async function loadStyles() {
    const current = ++selection;
    styleController?.abort();
    styleController = new AbortController();
    const signal = styleController.signal;
    styles = [];
    styleId = "";
    stylesLoading = true;
    presetError = "";
    try {
      const result = await api.json<Style[]>(
        `${characterPath(characterId)}/styles`,
        "GET",
        undefined,
        signal,
      );
      if (signal.aborted || controller.signal.aborted || current !== selection)
        return;
      styles = result;
      if (!styles.length)
        presetError =
          "スタイルがありません。キャラクターの設定を確認してください。";
    } catch (e) {
      if (
        !signal.aborted &&
        !controller.signal.aborted &&
        current === selection
      )
        presetError = report(e);
    } finally {
      if (current === selection && !controller.signal.aborted)
        stylesLoading = false;
    }
  }
  async function loadCharacters() {
    loading = true;
    presetError = "";
    styleController?.abort();
    selection++;
    styles = [];
    stylesLoading = false;
    try {
      const result = await api.json<Character[]>(
        "/characters",
        "GET",
        undefined,
        controller.signal,
      );
      if (controller.signal.aborted) return;
      characters = result;
      characterId = result.some((character) => character.id === characterId)
        ? characterId
        : result[0]?.id || "";
      if (characterId) await loadStyles();
    } catch (e) {
      if (!controller.signal.aborted) presetError = report(e);
    } finally {
      if (!controller.signal.aborted) loading = false;
    }
  }
  function accept(result: GenerationJob) {
    job = result;
    if (result.state === "succeeded") oncomplete();
  }
  async function submit() {
    if (
      submitting ||
      refreshing ||
      loading ||
      stylesLoading ||
      !valid ||
      maxSeconds === undefined
    )
      return;
    submitting = true;
    error = "";
    try {
      const result = await request.submit(
        {
          text,
          character_id: characterId,
          max_seconds: maxSeconds,
          steps,
          ...(styleId ? { style_id: styleId } : {}),
        },
        controller.signal,
      );
      if (!controller.signal.aborted) accept(result);
    } catch (e) {
      if (!controller.signal.aborted) error = report(e);
    } finally {
      if (!controller.signal.aborted) submitting = false;
    }
  }
  async function refresh() {
    if (!job || refreshing || submitting || refreshCoolingDown) return;
    refreshCoolingDown = true;
    refreshTimer = setTimeout(() => {
      refreshCoolingDown = false;
      refreshTimer = undefined;
    }, 2000);
    refreshing = true;
    error = "";
    try {
      const result = await request.refresh(job.id, controller.signal);
      if (!controller.signal.aborted) accept(result);
    } catch (e) {
      if (!controller.signal.aborted) error = report(e);
    } finally {
      if (!controller.signal.aborted) refreshing = false;
    }
  }
  onMount(() => {
    void loadCharacters();
  });
  onDestroy(() => {
    controller.abort();
    styleController?.abort();
    clearTimeout(refreshTimer);
  });
</script>

<section class="panel">
  <div class="toolbar">
    <div>
      <h2>音声を生成</h2>
      <p class="muted">
        キャラクターと話し方を選び、読み上げる文章を入力してください。
      </p>
    </div>
    <Button
      variant="ghost"
      onclick={loadCharacters}
      disabled={loading || stylesLoading || submitting}
      >キャラクターを更新</Button
    >
  </div>
  {#if presetError}<p class="error" role="alert">{presetError}</p>{/if}
  {#if loading}<p role="status">キャラクターとスタイルを読み込み中…</p>
  {:else if !characters.length && !presetError}
    <p class="empty">
      {api.role === "admin"
        ? "キャラクターがありません。「キャラクター」画面から声を登録してください。"
        : "キャラクターがありません。管理者に登録を依頼してください。"}
    </p>
  {/if}
  {#if characters.length}
    <form
      class="fields"
      onsubmit={(event) => {
        event.preventDefault();
        void submit();
      }}
    >
      <label
        >キャラクター<select
          bind:value={characterId}
          onchange={(event) => {
            characterId = event.currentTarget.value;
            void loadStyles();
          }}
          disabled={loading || submitting}
        >
          {#each characters as character (character.id)}<option
              value={character.id}>{character.name}</option
            >{/each}
        </select></label
      >
      <label
        >スタイル<select
          bind:value={styleId}
          disabled={loading || stylesLoading || submitting || !styles.length}
        >
          <option value=""
            >既定{defaultStyle ? `（${defaultStyle.name}）` : ""}</option
          >
          {#each styles as style (style.id)}
            {#if style.id !== defaultStyle?.id}<option value={style.id}
                >{style.name}</option
              >{/if}
          {/each}
        </select></label
      >
      {#if stylesLoading}<p role="status">スタイルを読み込み中…</p>{/if}
      <label
        >読み上げるテキスト<textarea
          bind:value={text}
          rows="5"
          required
          disabled={submitting}
          aria-describedby="generation-text-count"
          placeholder="ここに読み上げたい文章を入力"></textarea></label
      >
      <p id="generation-text-count" class:danger={length > 1000} class="muted">
        {length} / 1000文字
      </p>
      <label
        >最大音声長（秒）<input
          type="number"
          bind:value={maxSeconds}
          min="1"
          max="120"
          step="1"
          required
          disabled={submitting}
          aria-describedby="generation-max-seconds-help"
        /></label
      >
      <p id="generation-max-seconds-help" class="muted">
        文章から長さを自動予測し、指定した秒数を上限にします。
      </p>
      <label
        >生成ステップ数<select bind:value={steps} disabled={submitting}>
          <option value={4}>4</option>
          <option value={8}>8</option>
          <option value={16}>16</option>
        </select></label
      >
      <div class="actions">
        <Button
          type="submit"
          disabled={loading ||
            stylesLoading ||
            submitting ||
            refreshing ||
            !valid}>{submitting ? "送信中…" : "音声生成をリクエスト"}</Button
        >
      </div>
    </form>
  {/if}
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if job}
    <div class="row">
      <h3>直近のリクエスト</h3>
      <p>リクエストID: <code>{job.id}</code></p>
      <p role="status">状態: {states[job.state]}</p>
      {#if job.state === "failed"}<p class="error" role="alert">
          {new ApiError(500, job.error_code ?? "synthesis_failed").message}
        </p>{/if}
      {#if job.state === "queued" || job.state === "running"}
        <p class="muted">「状態を更新」で完了を確認できます。</p>
        <div class="actions">
          <Button
            variant="outline"
            onclick={refresh}
            disabled={refreshing || submitting || refreshCoolingDown}
            >{refreshing ? "確認中…" : "状態を更新"}</Button
          >
        </div>
      {:else if job.state === "succeeded"}<p class="success">
          音声が完成しました。下の一覧から再生できます。
        </p>{/if}
    </div>
  {/if}
</section>
