<script lang="ts">
  import { onMount, onDestroy } from "svelte";
  import WaveSurfer from "wavesurfer.js";
  import RegionsPlugin, {
    type Region,
  } from "wavesurfer.js/dist/plugins/regions.esm.js";
  import { Button } from "#lib/components/ui/button/index.ts";
  import type { Api, Reference } from "#lib/api.ts";
  import { readWaveform, trimRange, type TrimRange } from "#lib/waveform.ts";
  let {
    api,
    reference,
    onsave,
    oncancel,
  }: {
    api: Api;
    reference: Reference;
    onsave: (range: TrimRange) => Promise<void>;
    oncancel: () => void;
  } = $props();
  let loading = $state(true);
  let saving = $state(false);
  let ready = $state(false);
  let error = $state("");
  let duration = $state(0);
  let frame = $state(1 / 48000);
  let range = $state<TrimRange>({ start: 0, end: 0 });
  let waveform = $state<HTMLDivElement>();
  let playing = $state(false);
  let previewVersion = 0;
  let controller: AbortController;
  let wavesurfer: WaveSurfer | undefined;
  let region: Region | undefined;
  function stop() {
    previewVersion++;
    wavesurfer?.pause();
    playing = false;
  }
  function dispose() {
    stop();
    // loadBlobで作成したBlob URLとMediaElementもdestroyが解放する。
    wavesurfer?.destroy();
    wavesurfer = undefined;
    region = undefined;
  }
  function handles() {
    return (["start", "end"] as const).map((edge) => ({
      edge,
      element: region?.element?.querySelector<HTMLElement>(
        `[part~="region-handle-${edge === "start" ? "left" : "right"}"]`,
      ),
    }));
  }
  function describeHandles() {
    for (const { edge, element } of handles()) {
      if (!element) continue;
      element.tabIndex = 0;
      element.setAttribute("role", "slider");
      element.setAttribute(
        "aria-label",
        edge === "start" ? "トリミング開始位置" : "トリミング終了位置",
      );
      element.setAttribute(
        "aria-valuemin",
        String(edge === "start" ? 0 : range.start + frame),
      );
      element.setAttribute(
        "aria-valuemax",
        String(edge === "start" ? range.end - frame : duration),
      );
      element.setAttribute("aria-valuenow", String(range[edge]));
      element.setAttribute("aria-valuetext", `${range[edge].toFixed(3)}秒`);
    }
  }
  async function load() {
    controller?.abort();
    dispose();
    controller = new AbortController();
    const signal = controller.signal;
    loading = true;
    ready = false;
    error = "";
    try {
      const response = await api.request(
        reference.audio_url,
        "GET",
        undefined,
        signal,
      );
      const blob = await response.blob();
      const buffer = await blob.arrayBuffer();
      if (signal.aborted || !waveform) return;
      const wave = readWaveform(buffer);
      duration = wave.duration;
      frame = wave.frame;
      range = { start: 0, end: duration };
      const regions = RegionsPlugin.create();
      const instance = WaveSurfer.create({
        container: waveform,
        backend: "MediaElement",
        height: 140,
        waveColor: "#718bb3",
        progressColor: "#245bcc",
        cursorColor: "#182b42",
        interact: false,
        normalize: false,
        plugins: [regions],
      });
      wavesurfer = instance;
      instance.on("pause", () => {
        playing = false;
      });
      instance.on("finish", () => {
        playing = false;
      });
      instance.on("error", (e) => {
        if (!signal.aborted) error = e.message;
      });
      // 両方を必ず渡す。省略するとライブラリがWAV全体をWeb Audioでデコードする。
      await instance.loadBlob(blob, [wave.peaks], wave.duration);
      if (signal.aborted) return;
      region = regions.addRegion({
        id: "selection",
        start: 0,
        end: duration,
        minLength: frame,
        color: "#245bcc26",
        drag: true,
        resize: true,
      });
      regions.on("region-update", (updated) => {
        stop();
        range = { start: updated.start, end: updated.end };
        describeHandles();
      });
      describeHandles();
      for (const { edge, element } of handles()) {
        element?.addEventListener("keydown", (event) => key(event, edge), {
          signal,
        });
      }
      ready = true;
    } catch (e) {
      if (!signal.aborted) {
        error = e instanceof Error ? e.message : "音声を取得できませんでした。";
        dispose();
      }
    } finally {
      if (!signal.aborted) loading = false;
    }
  }
  function update(edge: keyof TrimRange, value: number) {
    if (saving) return;
    stop();
    range = trimRange(range, edge, value, duration, frame);
    region?.setOptions(range);
    describeHandles();
  }
  function key(event: KeyboardEvent, edge: keyof TrimRange) {
    let value = range[edge];
    if (["ArrowLeft", "ArrowDown"].includes(event.key))
      value -= event.shiftKey ? 1 : 0.01;
    else if (["ArrowRight", "ArrowUp"].includes(event.key))
      value += event.shiftKey ? 1 : 0.01;
    else if (event.key === "Home") value = 0;
    else if (event.key === "End") value = duration;
    else return;
    event.preventDefault();
    event.stopPropagation();
    update(edge, value);
  }
  async function preview() {
    stop();
    if (!wavesurfer) return;
    const version = previewVersion;
    playing = true;
    error = "";
    try {
      await wavesurfer.play(range.start, range.end);
    } catch (e) {
      if (version !== previewVersion) return;
      stop();
      error = e instanceof Error ? e.message : "試聴を開始できませんでした。";
    }
  }
  async function save() {
    stop();
    saving = true;
    error = "";
    try {
      await onsave(range);
    } catch (e) {
      error =
        e instanceof Error
          ? e.message
          : "保存できませんでした。再試行してください。";
    } finally {
      saving = false;
    }
  }
  onMount(() => {
    void load();
  });
  onDestroy(() => {
    controller?.abort();
    dispose();
  });
</script>

<div class="reference-editor" aria-label="参照音声のトリミング">
  <h3>音声をトリミング</h3>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if loading}<p role="status">波形を読み込み中…</p>{/if}
  <div class:editor-loading={!ready}>
    <p class="muted">
      両端のハンドルで残す範囲を調整できます。範囲全体をドラッグして移動できます。
    </p>
    <div class="waveform" bind:this={waveform} inert={loading || saving}></div>
  </div>
  {#if ready}
    <div class="trim-timeline">
      <span>0秒</span><span>{duration.toFixed(3)}秒</span>
    </div>
    <small
      >ハンドルにフォーカスして矢印キーで0.01秒、Shift＋矢印で1秒調整できます。</small
    >
    <div class="trim-inputs">
      <label
        >開始（秒）<input
          type="number"
          step="any"
          min="0"
          max={range.end - frame}
          value={range.start}
          disabled={saving}
          oninput={(e) => update("start", e.currentTarget.valueAsNumber)}
        /></label
      >
      <label
        >終了（秒）<input
          type="number"
          step="any"
          min={range.start + frame}
          max={duration}
          value={range.end}
          disabled={saving}
          oninput={(e) => update("end", e.currentTarget.valueAsNumber)}
        /></label
      >
      <p class="muted">選択: {(range.end - range.start).toFixed(3)}秒</p>
    </div>
    <div class="actions">
      <Button
        variant="outline"
        disabled={saving}
        onclick={() => (playing ? stop() : preview())}
        >{playing ? "試聴を停止" : "選択範囲を試聴"}</Button
      >
      <Button
        disabled={saving || (range.start === 0 && range.end === duration)}
        onclick={save}>{saving ? "保存中…" : "この範囲で置き換える"}</Button
      >
      <Button variant="ghost" disabled={saving} onclick={oncancel}
        >キャンセル</Button
      >
    </div>
    <small>保存すると元の参照音声を置き換えます。</small>
  {:else if !loading}
    <Button variant="outline" onclick={load}>再読み込み</Button>
  {/if}
  {#if !ready}<Button variant="ghost" onclick={oncancel}>キャンセル</Button
    >{/if}
</div>

<style>
  .reference-editor {
    margin-top: 18px;
    padding: 20px;
    border: 1px solid #bdcce0;
    border-radius: 8px;
    background: #f8faff;
  }
  .waveform {
    position: relative;
    height: 140px;
    margin: 22px 0 0;
    border-radius: 4px;
    background: #edf2f8;
    touch-action: none;
  }
  .waveform :global(::part(region)) {
    border-top: 2px solid #245bcc;
    border-bottom: 2px solid #245bcc;
  }
  .waveform :global(::part(region-handle-left)),
  .waveform :global(::part(region-handle-right)) {
    min-width: 14px;
    background: #245bcc;
    border: 2px solid white;
    border-radius: 4px;
  }
  .waveform :global(::part(region-handle-left)):focus-visible,
  .waveform :global(::part(region-handle-right)):focus-visible {
    outline: 3px solid #245bcc;
    outline-offset: 3px;
  }
  .editor-loading {
    visibility: hidden;
    height: 0;
    overflow: hidden;
  }
  .trim-timeline {
    display: flex;
    justify-content: space-between;
    margin: 10px 0;
    color: #607087;
    font-size: 0.85rem;
  }
  .trim-inputs {
    display: flex;
    flex-wrap: wrap;
    gap: 16px;
    align-items: end;
    margin-top: 18px;
  }
  .trim-inputs label {
    flex: 1;
    min-width: 120px;
  }
  .trim-inputs p {
    flex: 1;
    min-width: 120px;
    margin-bottom: 10px;
  }
  .actions {
    margin-bottom: 12px;
  }
  @media (max-width: 700px) {
    .reference-editor {
      padding: 16px 12px;
    }
  }
</style>
