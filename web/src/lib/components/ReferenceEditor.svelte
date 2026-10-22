<script lang="ts">
  import { onMount, onDestroy } from "svelte";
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
  let error = $state("");
  let peaks = $state<number[]>([]);
  let duration = $state(0);
  let frame = $state(1 / 48000);
  let range = $state<TrimRange>({ start: 0, end: 0 });
  let url = $state("");
  let player = $state<HTMLAudioElement>();
  let waveform = $state<HTMLDivElement>();
  let playing = $state(false);
  let previewVersion = 0;
  let position = $state(0);
  let raf = 0;
  let stopTimer: ReturnType<typeof setTimeout> | undefined;
  let controller: AbortController;
  function stop() {
    previewVersion++;
    player?.pause();
    cancelAnimationFrame(raf);
    clearTimeout(stopTimer);
    playing = false;
  }
  async function load() {
    controller?.abort();
    controller = new AbortController();
    const signal = controller.signal;
    loading = true;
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
      if (signal.aborted) return;
      const wave = readWaveform(buffer);
      peaks = wave.peaks;
      duration = wave.duration;
      frame = wave.frame;
      range = { start: 0, end: duration };
      url = URL.createObjectURL(blob);
    } catch (e) {
      if (!signal.aborted)
        error = e instanceof Error ? e.message : "音声を取得できませんでした。";
    } finally {
      if (!signal.aborted) loading = false;
    }
  }
  function update(edge: keyof TrimRange, value: number) {
    stop();
    range = trimRange(range, edge, value, duration, frame);
    position = range.start;
  }
  function drag(event: PointerEvent, edge: keyof TrimRange) {
    if (saving) return;
    event.preventDefault();
    const target = event.currentTarget as HTMLButtonElement;
    target.focus({ preventScroll: true });
    target.setPointerCapture(event.pointerId);
    const move = (e: PointerEvent) => {
      if (!waveform) return;
      const rect = waveform.getBoundingClientRect();
      update(edge, ((e.clientX - rect.left) / rect.width) * duration);
    };
    const end = () => {
      target.removeEventListener("pointermove", move);
      target.removeEventListener("lostpointercapture", end);
    };
    target.addEventListener("pointermove", move);
    target.addEventListener("lostpointercapture", end, { once: true });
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
    update(edge, value);
  }
  async function preview() {
    stop();
    if (!player) return;
    const audioPlayer = player;
    const version = previewVersion;
    playing = true;
    error = "";
    try {
      audioPlayer.currentTime = range.start;
      await audioPlayer.play();
      if (controller.signal.aborted || version !== previewVersion) return;
      playing = true;
      const tick = () => {
        position = audioPlayer.currentTime;
        if (position >= range.end || audioPlayer.ended) stop();
        else raf = requestAnimationFrame(tick);
      };
      raf = requestAnimationFrame(tick);
      stopTimer = setTimeout(
        stop,
        Math.max(0, range.end - audioPlayer.currentTime) * 1000,
      );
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
    stop();
    if (url) URL.revokeObjectURL(url);
  });
</script>

<div class="reference-editor" aria-label="参照音声のトリミング">
  <h3>音声をトリミング</h3>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if loading}
    <p role="status">波形を読み込み中…</p>
  {:else if url}
    <p class="muted">両端のハンドルを動かして、残す範囲を選んでください。</p>
    <div class="waveform" bind:this={waveform}>
      <svg viewBox="0 0 1000 120" preserveAspectRatio="none" aria-hidden="true">
        <line x1="0" x2="1000" y1="60" y2="60" stroke="#bdcce0" />
        {#each peaks as peak, i}
          <line
            x1={((i + 0.5) / peaks.length) * 1000}
            x2={((i + 0.5) / peaks.length) * 1000}
            y1={60 - Math.max(1, peak * 54)}
            y2={60 + Math.max(1, peak * 54)}
            stroke="#718bb3"
            stroke-width="2"
          />
        {/each}
      </svg>
      <div
        class="trim-selection"
        style:left={`${(range.start / duration) * 100}%`}
        style:width={`${((range.end - range.start) / duration) * 100}%`}
      ></div>
      {#each ["start", "end"] as edge}
        {@const boundary = edge as keyof TrimRange}
        <button
          class="trim-handle"
          class:trim-end={boundary === "end"}
          role="slider"
          aria-label={boundary === "start"
            ? "トリミング開始位置"
            : "トリミング終了位置"}
          aria-valuemin={boundary === "start" ? 0 : range.start + frame}
          aria-valuemax={boundary === "start" ? range.end - frame : duration}
          aria-valuenow={range[boundary]}
          aria-valuetext={`${range[boundary].toFixed(3)}秒`}
          style:left={`${(range[boundary] / duration) * 100}%`}
          disabled={saving}
          onpointerdown={(e) => drag(e, boundary)}
          onkeydown={(e) => key(e, boundary)}><span></span></button
        >
      {/each}
      {#if playing}<div
          class="trim-playhead"
          style:left={`${(position / duration) * 100}%`}
        ></div>{/if}
    </div>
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
    <audio bind:this={player} src={url} preload="auto" onended={stop}
      ><track kind="captions" /></audio
    >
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
  {:else}
    <Button variant="outline" onclick={load}>再読み込み</Button>
  {/if}
  {#if !url}<Button variant="ghost" onclick={oncancel}>キャンセル</Button>{/if}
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
    margin: 22px 14px 0;
    touch-action: none;
  }
  svg {
    width: 100%;
    height: 100%;
    background: #edf2f8;
    border-radius: 4px;
  }
  .trim-selection {
    position: absolute;
    top: 0;
    bottom: 0;
    background: #245bcc1c;
    border-top: 2px solid #245bcc;
    border-bottom: 2px solid #245bcc;
    pointer-events: none;
  }
  .trim-handle {
    position: absolute;
    top: -8px;
    height: 156px;
    width: 28px;
    padding: 0;
    transform: translateX(-50%);
    border: 0;
    background: transparent;
    touch-action: none;
    cursor: ew-resize;
  }
  .trim-handle::before {
    content: "";
    position: absolute;
    inset: 0 12px;
    background: #245bcc;
  }
  .trim-handle span {
    position: absolute;
    top: 56px;
    left: 5px;
    width: 18px;
    height: 42px;
    border-radius: 4px;
    background: #245bcc;
    border: 2px solid white;
  }
  .trim-end {
    z-index: 1;
  }
  .trim-playhead {
    position: absolute;
    top: 0;
    bottom: 0;
    width: 2px;
    background: #182b42;
    pointer-events: none;
  }
  .trim-timeline {
    display: flex;
    justify-content: space-between;
    margin: 10px 14px;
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
