<script lang="ts">
  import { onDestroy } from "svelte";
  import {
    readReferences,
    validateReferenceCount,
    type WavUpload,
  } from "#lib/references.ts";
  let {
    value = $bindable([]),
    disabled = false,
    label = "参照WAV（一式）",
    maxFiles = 4,
    hint = "合計500MB以下。サーバーでも検証します。",
  }: {
    value?: WavUpload[];
    disabled?: boolean;
    label?: string;
    maxFiles?: number;
    hint?: string;
  } = $props();
  let error = $state("");
  let reading = $state(false);
  let revision = 0;
  let picker = $state<HTMLInputElement>();
  $effect(() => {
    if (!reading && !value.length && picker) picker.value = "";
  });
  onDestroy(() => {
    revision++;
  });
  async function choose(event: Event) {
    const current = ++revision;
    value = [];
    error = "";
    reading = true;
    try {
      const files = await readReferences(
        Array.from((event.target as HTMLInputElement).files ?? []),
        maxFiles,
      );
      if (current === revision) {
        validateReferenceCount(files.length, maxFiles);
        value = files;
      }
    } catch (e) {
      if (current === revision)
        error = e instanceof Error ? e.message : "WAVを読み込めませんでした。";
    } finally {
      if (current === revision) reading = false;
    }
  }
</script>

<label
  >{label}<input
    bind:this={picker}
    type="file"
    accept=".wav,audio/wav"
    multiple
    onchange={choose}
    disabled={disabled || reading || maxFiles < 1}
  />
</label>
<small>PCM16・1〜{maxFiles}本。{hint}</small>
{#if reading}
  <p role="status">WAVを確認しています…</p>
{/if}
{#if error}
  <p class="error" role="alert">
    {error}
  </p>
{/if}
{#if value.length}
  <ul>
    {#each value as file}
      <li>
        {file.name} <small> {file.seconds.toFixed(1)}秒</small>
      </li>
    {/each}
  </ul>
{/if}
