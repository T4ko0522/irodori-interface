<script lang="ts">
  import { onMount, onDestroy } from "svelte";
  import { Button } from "#lib/components/ui/button/index.ts";
  import {
    Api,
    characterPath,
    type Character,
    type Style,
    type Reference,
  } from "#lib/api.ts";
  import { AudioSession } from "#lib/audio.ts";
  import ReferenceFiles from "./ReferenceFiles.svelte";
  import ReferenceEditor from "./ReferenceEditor.svelte";
  import type { TrimRange } from "#lib/waveform.ts";
  import {
    referenceBody,
    validateReferenceCount,
    type WavUpload,
  } from "#lib/references.ts";
  let {
    api,
    onbusychange,
  }: { api: Api; onbusychange?: (busy: boolean) => void } = $props();
  const canManage = $derived(api.role === "admin");
  let referenceEdit = $state<Reference | null>(null);
  $effect(() => {
    onbusychange?.(busy);
  });
  let characters = $state<Character[]>([]);
  let selected = $state<Character | null>(null);
  let styles = $state<Style[]>([]);
  let references = $state<Reference[]>([]);
  let creating = $state(false);
  let editing = $state(false);
  let name = $state("");
  let description = $state("");
  let caption = $state("");
  let defaultStyle = $state("");
  let uploads = $state<WavUpload[]>([]);
  let replacements = $state<WavUpload[]>([]);
  let addingReferences = $state(false);
  let additions = $state<WavUpload[]>([]);
  const remainingReferences = $derived(Math.max(0, 4 - references.length));
  let styleEdit = $state<string | null>(null);
  let styleName = $state("");
  let styleCaption = $state("");
  let busy = $state(false);
  let loading = $state(true);
  let error = $state("");
  let success = $state("");
  let audioUrl = $state("");
  let audioId = $state("");
  let player = $state<HTMLAudioElement>();
  let audioLoading = $state("");
  const controller = new AbortController();
  const audio = new AudioSession();
  let selection = 0;
  function report(e: unknown) {
    if (!controller.signal.aborted)
      error = e instanceof Error ? e.message : "操作に失敗しました。";
  }
  async function list() {
    loading = true;
    try {
      const result = await api.json<Character[]>(
        "/characters",
        "GET",
        undefined,
        controller.signal,
      );
      if (!controller.signal.aborted) characters = result;
    } catch (e) {
      report(e);
    } finally {
      loading = false;
    }
  }
  async function open(character: Character) {
    referenceEdit = null;
    addingReferences = false;
    additions = [];
    const version = ++selection;
    audio.clear();
    audioUrl = "";
    selected = character;
    creating = false;
    editing = false;
    styleEdit = null;
    error = "";
    success = "";
    loading = true;
    styles = [];
    references = [];
    replacements = [];
    try {
      const path = characterPath(character.id);
      const [newStyles, newReferences] = await Promise.all([
        api.json<Style[]>(
          `${path}/styles`,
          "GET",
          undefined,
          controller.signal,
        ),
        canManage
          ? api.json<Reference[]>(
              `${path}/references`,
              "GET",
              undefined,
              controller.signal,
            )
          : Promise.resolve([]),
      ]);
      if (version === selection && !controller.signal.aborted) {
        styles = newStyles;
        references = newReferences;
      }
    } catch (e) {
      report(e);
    } finally {
      if (version === selection) loading = false;
    }
  }
  function create() {
    referenceEdit = null;
    addingReferences = false;
    additions = [];
    selection++;
    selected = null;
    creating = true;
    editing = false;
    styleEdit = null;
    name = "";
    description = "";
    caption = "";
    uploads = [];
    error = "";
    success = "";
    audio.clear();
    audioUrl = "";
  }
  function edit() {
    if (!selected) return;
    name = selected.name;
    description = selected.description;
    defaultStyle = selected.default_style_id;
    editing = true;
  }
  async function mutate(action: () => Promise<void>, message: string) {
    busy = true;
    error = "";
    success = "";
    try {
      await action();
      if (!controller.signal.aborted) success = message;
    } catch (e) {
      report(e);
    } finally {
      busy = false;
    }
  }
  async function saveCharacter() {
    await mutate(async () => {
      if (creating) {
        const character = await api.json<Character>(
          "/characters",
          "POST",
          referenceBody(uploads, {
            name,
            description,
            caption,
          }),
          controller.signal,
        );
        if (controller.signal.aborted) return;
        await list();
        await open(character);
      } else if (selected) {
        const result = await api.json<Character>(
          characterPath(selected.id),
          "PATCH",
          { name, description, default_style_id: defaultStyle },
          controller.signal,
        );
        if (controller.signal.aborted) return;
        selected = result;
        editing = false;
        await list();
      }
    }, "キャラクターを保存しました。");
  }
  async function removeCharacter() {
    if (!selected || !confirm(`「${selected.name}」を削除しますか？`)) return;
    const id = selected.id;
    await mutate(async () => {
      await api.json(characterPath(id), "DELETE", undefined, controller.signal);
      if (controller.signal.aborted) return;
      selection++;
      selected = null;
      audio.clear();
      audioUrl = "";
      await list();
    }, "キャラクターを削除しました。");
  }
  function editStyle(style?: Style) {
    styleEdit = style?.id || "";
    styleName = style?.name || "";
    styleCaption = style?.caption || "";
  }
  async function saveStyle() {
    if (!selected) return;
    const path = characterPath(selected.id);
    await mutate(async () => {
      await api.json(
        `${path}/styles${styleEdit ? `/${encodeURIComponent(styleEdit)}` : ""}`,
        styleEdit ? "PATCH" : "POST",
        { name: styleName, caption: styleCaption },
        controller.signal,
      );
      const result = await api.json<Style[]>(
        `${path}/styles`,
        "GET",
        undefined,
        controller.signal,
      );
      if (controller.signal.aborted) return;
      styles = result;
      styleEdit = null;
    }, "スタイルを保存しました。");
  }
  async function removeStyle(style: Style) {
    if (!selected || !confirm(`スタイル「${style.name}」を削除しますか？`))
      return;
    const path = characterPath(selected.id);
    await mutate(async () => {
      await api.json(
        `${path}/styles/${encodeURIComponent(style.id)}`,
        "DELETE",
        undefined,
        controller.signal,
      );
      const result = await api.json<Style[]>(
        `${path}/styles`,
        "GET",
        undefined,
        controller.signal,
      );
      if (!controller.signal.aborted) styles = result;
    }, "スタイルを削除しました。");
  }
  async function replace() {
    if (
      !selected ||
      !confirm(
        `「${selected.name}」の参照音声を選択した${replacements.length}本にすべて差し替えますか？`,
      )
    )
      return;
    const path = characterPath(selected.id);
    await mutate(async () => {
      const result = await api.json<Reference[]>(
        `${path}/references`,
        "PUT",
        referenceBody(replacements),
        controller.signal,
      );
      if (controller.signal.aborted) return;
      referenceEdit = null;
      player?.pause();
      audio.clear();
      audioUrl = "";
      references = result;
      replacements = [];
    }, "参照音声を差し替えました。");
  }
  function startAddingReferences() {
    if (busy || loading || !canManage || remainingReferences < 1) return;
    player?.pause();
    audio.clear();
    audioUrl = "";
    additions = [];
    addingReferences = true;
    error = "";
    success = "";
  }
  async function addReferences() {
    if (!selected || !canManage || !addingReferences || busy) return;
    const path = `${characterPath(selected.id)}/references`;
    await mutate(async () => {
      validateReferenceCount(additions.length, remainingReferences);
      const result = await api.json<Reference[]>(
        path,
        "POST",
        referenceBody(additions),
        controller.signal,
      );
      if (controller.signal.aborted) return;
      references = result;
      additions = [];
      addingReferences = false;
    }, "参照音声を追加しました。");
  }
  function editReference(reference: Reference) {
    player?.pause();
    audio.clear();
    audioUrl = "";
    referenceEdit = reference;
    error = "";
    success = "";
  }
  async function saveReference(range: TrimRange) {
    if (!selected || !referenceEdit || busy) return;
    const path = `${characterPath(selected.id)}/references/${encodeURIComponent(referenceEdit.id)}`;
    busy = true;
    error = "";
    success = "";
    try {
      const result = await api.json<Reference[]>(
        path,
        "PATCH",
        { start_seconds: range.start, end_seconds: range.end },
        controller.signal,
      );
      if (controller.signal.aborted) return;
      references = result;
      referenceEdit = null;
      success = "参照音声をトリミングしました。";
    } finally {
      busy = false;
    }
  }
  async function removeReference(reference: Reference, index: number) {
    if (
      !selected ||
      references.length <= 1 ||
      !confirm(`参照音声 ${index + 1} を削除しますか？`)
    )
      return;
    const path = `${characterPath(selected.id)}/references/${encodeURIComponent(reference.id)}`;
    await mutate(async () => {
      player?.pause();
      audio.clear();
      audioUrl = "";
      const result = await api.json<Reference[]>(
        path,
        "DELETE",
        undefined,
        controller.signal,
      );
      if (controller.signal.aborted) return;
      references = result;
    }, "参照音声を削除しました。");
  }
  async function play(reference: Reference) {
    player?.pause();
    audioLoading = reference.id;
    error = "";
    audioUrl = "";
    try {
      const url = await audio.load(api, reference.audio_url, () =>
        player?.pause(),
      );
      if (url) {
        audioUrl = url;
        audioId = reference.id;
      }
    } catch (e) {
      report(e);
    } finally {
      if (audioLoading === reference.id) audioLoading = "";
    }
  }
  onMount(() => {
    void list();
  });
  onDestroy(() => {
    controller.abort();
    player?.pause();
    audio.clear();
    onbusychange?.(false);
  });
</script>

<div class="toolbar">
  <div>
    <h1>
      {creating
        ? "キャラクターを作成"
        : selected
          ? selected.name
          : "キャラクター"}
    </h1>
    <p class="muted">声の個性と、話し方を整える。</p>
  </div>
  {#if selected || creating}
    <Button
      variant="outline"
      disabled={busy}
      onclick={() => {
        referenceEdit = null;
        addingReferences = false;
        additions = [];
        selection++;
        selected = null;
        creating = false;
        error = "";
        success = "";
        audio.clear();
        audioUrl = "";
      }}>一覧に戻る</Button
    >
  {:else if canManage}
    <Button onclick={create}>新規作成</Button>
  {/if}
</div>
{#if !canManage}
  <p class="muted">
    音声生成専用の鍵で接続しています。キャラクターとスタイルは閲覧のみ可能です。
  </p>
{/if}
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
{#if canManage && (creating || editing)}
  <section class="panel">
    <h2>
      {creating ? "声の基本情報" : "基本情報を編集"}
    </h2>
    <form
      class="fields"
      onsubmit={(e) => {
        e.preventDefault();
        void saveCharacter();
      }}
    >
      <label
        >名前<input
          bind:value={name}
          required
          maxlength="100"
          disabled={busy}
        />
      </label>
      <label
        >説明<textarea bind:value={description} maxlength="2000" disabled={busy}
        ></textarea>
      </label>
      {#if creating}
        <label
          >既定スタイルのcaption<textarea
            bind:value={caption}
            required
            maxlength="2000"
            disabled={busy}></textarea>
        </label>
        <ReferenceFiles bind:value={uploads} disabled={busy} />
      {:else}
        <label
          >既定スタイル<select bind:value={defaultStyle} disabled={busy}>
            {#each styles as style}
              <option value={style.id}>
                {style.name}
              </option>
            {/each}
          </select>
        </label>
      {/if}
      <div class="actions">
        <Button type="submit" disabled={busy || (creating && !uploads.length)}>
          {busy ? "保存中…" : "保存"}
        </Button>
        <Button
          variant="outline"
          disabled={busy}
          onclick={() => {
            if (creating) creating = false;
            editing = false;
            error = "";
          }}>キャンセル</Button
        >
      </div>
    </form>
  </section>
{:else if selected}
  <section class="panel">
    <div class="toolbar">
      <h2>基本情報</h2>
      {#if canManage}<Button
          variant="outline"
          onclick={edit}
          disabled={busy || loading || addingReferences}>編集</Button
        >{/if}
    </div>
    <p>
      {selected.description || "説明はありません。"}
    </p>
    <p class="muted">
      既定スタイル: {styles.find(
        (style) => style.id === selected?.default_style_id,
      )?.name || "読み込み中"}
    </p>
    {#if canManage}<Button
        variant="destructive"
        onclick={removeCharacter}
        disabled={busy || addingReferences}>「{selected.name}」を削除</Button
      >{/if}
  </section>
{:else}
  <section class="panel">
    <div class="toolbar">
      <h2>登録済みキャラクター</h2>
      <Button variant="ghost" onclick={list} disabled={loading}>更新</Button>
    </div>
    {#if loading}
      <p role="status">読み込み中…</p>
    {:else if characters.length === 0}
      <p class="empty">
        {canManage
          ? "キャラクターがありません。「新規作成」から声を登録してください。"
          : "キャラクターがありません。管理者に登録を依頼してください。"}
      </p>
    {:else}
      <div class="list">
        {#each characters as character (character.id)}
          <article class="row">
            <h3>
              <button
                class="text-left text-[#245bcc] font-bold"
                onclick={() => open(character)}
              >
                {character.name}
              </button>
            </h3>
            <p class="muted">
              {character.description || "説明はありません。"}
            </p>
          </article>
        {/each}
      </div>
    {/if}
  </section>
{/if}
{#if selected && !creating}
  {#if loading}
    <p role="status">
      {canManage ? "スタイルと参照音声を読み込み中…" : "スタイルを読み込み中…"}
    </p>
  {/if}
  <section class="panel">
    <div class="toolbar">
      <div>
        <h2>スタイル</h2>
        {#if canManage}<small
            >既定スタイルは、別のスタイルを既定にするまで削除できません。</small
          >{/if}
      </div>
      {#if canManage}<Button
          variant="outline"
          onclick={() => editStyle()}
          disabled={busy || loading || editing || addingReferences}
          >スタイルを追加</Button
        >{/if}
    </div>
    {#if canManage && styleEdit !== null}
      <form
        class="fields"
        onsubmit={(e) => {
          e.preventDefault();
          void saveStyle();
        }}
      >
        <label
          >スタイル名<input
            bind:value={styleName}
            required
            maxlength="100"
            disabled={busy}
          />
        </label>
        <label
          >caption<textarea
            bind:value={styleCaption}
            required
            maxlength="2000"
            disabled={busy}></textarea>
        </label>
        <div class="actions">
          <Button type="submit" disabled={busy}>
            {busy ? "保存中…" : "保存"}
          </Button>
          <Button
            variant="outline"
            disabled={busy}
            onclick={() => (styleEdit = null)}>キャンセル</Button
          >
        </div>
      </form>
    {:else}
      <div class="list">
        {#each styles as style (style.id)}
          <article class="row">
            <h3>
              {style.name}
              {#if style.id === selected.default_style_id}
                <span class="badge">既定</span>
              {/if}
            </h3>
            <p>
              {style.caption}
            </p>
            {#if canManage}<div class="actions">
                <Button
                  size="sm"
                  variant="outline"
                  onclick={() => editStyle(style)}
                  disabled={busy || editing || addingReferences}>編集</Button
                >
                <Button
                  size="sm"
                  variant="ghost"
                  onclick={() => removeStyle(style)}
                  disabled={busy ||
                    editing ||
                    addingReferences ||
                    style.id === selected.default_style_id}>削除</Button
                >
              </div>{/if}
          </article>
        {/each}
      </div>
    {/if}
  </section>
  {#if canManage}<section class="panel">
      <div class="toolbar">
        <h2>参照音声 <small>（{references.length}/4本）</small></h2>
        <Button
          variant="outline"
          onclick={startAddingReferences}
          disabled={busy ||
            loading ||
            addingReferences ||
            referenceEdit !== null ||
            editing ||
            styleEdit !== null ||
            replacements.length > 0 ||
            remainingReferences === 0}>参照音声を追加</Button
        >
      </div>
      {#if !loading && remainingReferences === 0}
        <p class="muted">
          参照音声は上限の4本です。追加するには既存の音声を削除してください。
        </p>
      {/if}
      <p class="muted">
        この声のもとになる音声です。変更は今後受け付ける生成に反映されます。参照音声は最低1本必要です。
      </p>
      <div class="list">
        {#each references as reference, i (reference.id)}
          <div class="row">
            <div class="toolbar">
              <span>参照音声 {i + 1} </span>
              <div class="flex gap-2 flex-wrap">
                <Button
                  size="sm"
                  variant="outline"
                  onclick={() => play(reference)}
                  disabled={busy ||
                    referenceEdit !== null ||
                    audioLoading === reference.id}
                >
                  {audioLoading === reference.id ? "取得中…" : "試聴"}
                </Button>
                <Button
                  size="sm"
                  variant="outline"
                  onclick={() => editReference(reference)}
                  disabled={busy ||
                    loading ||
                    referenceEdit !== null ||
                    addingReferences}>トリミング</Button
                >
                <Button
                  size="sm"
                  variant="ghost"
                  onclick={() => removeReference(reference, i)}
                  disabled={busy ||
                    loading ||
                    referenceEdit !== null ||
                    addingReferences ||
                    references.length <= 1}>削除</Button
                >
              </div>
            </div>
            {#if referenceEdit?.id === reference.id}
              {#key referenceEdit}
                <ReferenceEditor
                  {api}
                  {reference}
                  onsave={saveReference}
                  oncancel={() => (referenceEdit = null)}
                />
              {/key}
            {/if}
            {#if audioId === reference.id && audioUrl}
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
          </div>
        {/each}
      </div>
      {#if addingReferences}
        <form
          class="fields"
          onsubmit={(event) => {
            event.preventDefault();
            void addReferences();
          }}
        >
          <h3>参照音声を追加</h3>
          <p class="muted">
            既存の音声を残して、あと{remainingReferences}本追加できます。
          </p>
          <ReferenceFiles
            bind:value={additions}
            label="追加する参照WAV"
            maxFiles={remainingReferences}
            disabled={busy}
            hint="既存の音声と合わせて合計500MB以下。合計容量はサーバーで確認します。"
          />
          <div class="actions">
            <Button
              type="submit"
              disabled={busy ||
                !additions.length ||
                additions.length > remainingReferences}
              >{busy ? "追加中…" : "選択した音声を追加"}</Button
            >
            <Button
              variant="outline"
              disabled={busy}
              onclick={() => {
                additions = [];
                addingReferences = false;
                error = "";
              }}>キャンセル</Button
            >
          </div>
        </form>
      {/if}
      <hr class="section-divider" />
      <h3>音声一式を差し替える</h3>
      <ReferenceFiles
        bind:value={replacements}
        disabled={busy || referenceEdit !== null || addingReferences}
      />
      <div class="actions">
        <Button
          onclick={replace}
          disabled={busy ||
            loading ||
            referenceEdit !== null ||
            addingReferences ||
            !replacements.length}
        >
          {busy ? "保存中…" : "選択した音声一式に差し替え"}
        </Button>
        <Button
          variant="outline"
          disabled={busy || addingReferences || !replacements.length}
          onclick={() => (replacements = [])}>キャンセル</Button
        >
      </div>
    </section>{/if}
{/if}
