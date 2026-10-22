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
  let position = $state(0);
  let playbackMode = $state<"normal" | "selection" | null>(null);
  let pendingPlay: Promise<void> | undefined;
  let requestedSeek: number | null = null;
  let previewVersion = 0;
  let controller: AbortController;
  let wavesurfer: WaveSurfer | undefined;
  let region: Region | undefined;
  function stop() {
    previewVersion++;
    requestedSeek = null;
    wavesurfer?.pause();
    playing = false;
    playbackMode = null;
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
      position = 0;
      const regions = RegionsPlugin.create();
      const instance = WaveSurfer.create({
        container: waveform,
        backend: "MediaElement",
        height: 140,
        waveColor: "#718bb3",
        progressColor: "#245bcc",
        cursorColor: "#b42336",
        cursorWidth: 3,
        interact: true,
        normalize: false,
        plugins: [regions],
      });
      wavesurfer = instance;
      const stopAtSelectionEnd = (time: number) => {
        if (
          signal.aborted ||
          requestedSeek !== null ||
          !playing ||
          playbackMode !== "selection" ||
          time < range.end
        )
          return false;
        const end = range.end;
        // 開始位置が確定してから末尾を判定し、古いtimeupdateで試聴を止めない。
        // stopで先にmodeを解除し、setTimeが発行するtimeupdateの再入を防ぐ。
        stop();
        instance.setTime(end);
        position = end;
        return true;
      };
      instance.on("timeupdate", (time) => {
        if (signal.aborted || stopAtSelectionEnd(time)) return;
        if (requestedSeek === null) position = time;
      });
      const media = instance.getMediaElement();
      const settleSeek = () => {
        if (signal.aborted || !media || requestedSeek === null) return;
        const target = requestedSeek;
        const tolerance = playing ? 0.05 : frame / 2;
        if (
          !media.seeking &&
          Math.abs(media.currentTime - target) <= tolerance
        ) {
          requestedSeek = null;
          position = media.currentTime;
          stopAtSelectionEnd(media.currentTime);
        } else if (!media.seeking && media.readyState >= 3) {
          // 連続seek中の古いseekingイベントがlibraryのpendingTimeを消しても、最後の指定を再適用する。
          instance.setTime(target);
        }
      };
      media?.addEventListener("seeked", settleSeek, { signal });
      media?.addEventListener("canplay", settleSeek, { signal });
      instance.on("click", (relativeX) => seek(relativeX * duration));
      instance.on("play", () => {
        playing = playbackMode !== null;
      });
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
      regions.on("region-clicked", (_region, event) => {
        if (
          handles().some(({ element }) =>
            element?.contains(event.target as Node),
          )
        )
          return;
        const rect = instance.getWrapper().getBoundingClientRect();
        seek(((event.clientX - rect.left) / rect.width) * duration);
      });
      describeHandles();
      for (const { edge, element } of handles()) {
        element?.addEventListener("keydown", (event) => key(event, edge), {
          signal,
        });
        element?.addEventListener("click", (event) => event.stopPropagation(), {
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
  function seek(time: number) {
    if (saving || !Number.isFinite(time)) return;
    const resume = playing && playbackMode === "normal";
    // 通常再生はそのまま移動し、選択試聴だけ停止して終了境界を持ち越さない。
    if (!resume) stop();
    position = Math.max(0, Math.min(time, duration));
    requestedSeek = position;
    wavesurfer?.setTime(position);
    // 再生開始待ちなら、確定した移動先から次の再生要求を開始する。
    if (resume && pendingPlay) void startPlayback("normal");
  }
  async function startPlayback(mode: "normal" | "selection") {
    if (!wavesurfer || saving) return;
    const instance = wavesurfer;
    const start =
      mode === "selection" ? range.start : position >= duration ? 0 : position;
    stop();
    const version = previewVersion;
    const previous = pendingPlay;
    playbackMode = mode;
    playing = true;
    error = "";
    const task = (async () => {
      // 前回の非同期playが新しい再生や停止に混ざらないよう、完了後に次を開始する。
      await previous?.catch(() => undefined);
      if (version !== previewVersion || controller.signal.aborted) return;
      requestedSeek = start;
      position = start;
      instance.setTime(start);
      // 末尾停止はtimeupdateで所有し、setTimeによるlibrary内終了位置の解除に依存しない。
      await instance.play();
      if (version !== previewVersion || controller.signal.aborted) {
        instance.pause();
        instance.setTime(instance.getCurrentTime());
      }
    })();
    pendingPlay = task;
    try {
      await task;
    } catch (e) {
      if (version !== previewVersion) return;
      stop();
      error = e instanceof Error ? e.message : "再生を開始できませんでした。";
    } finally {
      if (pendingPlay === task) pendingPlay = undefined;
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
      <span>0秒</span><output aria-label="現在の再生位置"
        >{position.toFixed(3)} / {duration.toFixed(3)} 秒</output
      ><span>{duration.toFixed(3)}秒</span>
    </div>
    <label class="playback-position"
      >再生位置
      <input
        type="range"
        min="0"
        max={duration}
        step={Math.min(0.01, duration)}
        value={position}
        aria-valuetext={`${position.toFixed(3)}秒 / ${duration.toFixed(3)}秒`}
        disabled={saving}
        oninput={(event) => seek(event.currentTarget.valueAsNumber)}
      />
    </label>
    <small
      >波形のクリックやスライダーで再生位置を移動します。選択範囲の試聴中は一時停止します。</small
    >
    <div class="actions playback-actions">
      <Button
        variant="outline"
        disabled={saving}
        onclick={() =>
          playing && playbackMode === "normal"
            ? stop()
            : startPlayback("normal")}
        >{playing && playbackMode === "normal"
          ? "一時停止"
          : "現在位置から再生"}</Button
      >
      <Button
        variant="outline"
        disabled={saving}
        onclick={() =>
          playing && playbackMode === "selection"
            ? stop()
            : startPlayback("selection")}
        >{playing && playbackMode === "selection"
          ? "試聴を停止"
          : "選択範囲を試聴"}</Button
      >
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
  .waveform :global(::part(cursor)) {
    z-index: 5;
    pointer-events: none;
  }
  .playback-position {
    gap: 2px;
  }
  .playback-position input {
    padding: 0;
    border: 0;
    accent-color: #b42336;
    cursor: ew-resize;
    height: 28px;
  }
  .trim-timeline output {
    font-variant-numeric: tabular-nums;
    font-weight: 600;
    color: #182b42;
  }
  .playback-actions {
    margin-top: 14px;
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
