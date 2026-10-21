<script lang="ts">
  import { readReferences, type WavUpload } from "#lib/references.ts";
  let {
    value = $bindable([]),
    disabled = false,
  }: { value?: WavUpload[]; disabled?: boolean } = $props();
  let error = $state("");
  let reading = $state(false);
  let revision = 0;
  async function choose(event: Event) {
    const current = ++revision;
    value = [];
    error = "";
    reading = true;
    try {
      const files = await readReferences(
        Array.from((event.target as HTMLInputElement).files ?? []),
      );
      if (current === revision) value = files;
    } catch (e) {
      if (current === revision)
        error = e instanceof Error ? e.message : "WAVを読み込めませんでした。";
    } finally {
      if (current === revision) reading = false;
    }
  }
</script>

<label
  >参照WAV（一式）<input
    type="file"
    accept=".wav,audio/wav"
    multiple
    onchange={choose}
    disabled={disabled || reading}
  />
</label>
<small>PCM16・1〜30秒・1〜4本。合計16 MiB以下。サーバーでも検証します。</small>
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
