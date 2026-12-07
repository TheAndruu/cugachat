<script lang="ts">
  import Combobox from '../../components/Combobox.svelte';
  import Toggle from '../../components/Toggle.svelte';
  import { api } from '../../lib/api';
  import { app } from '../../lib/app.svelte';
  import type { STTKeyStatus, SystemSettings } from '../../lib/types';

  let s = $state<SystemSettings | null>(null);
  let key = $state<STTKeyStatus | null>(null);
  let keyInput = $state('');
  let editingKey = $state(false);
  let models = $state<string[]>([]);
  // Providers list every model (DeepInfra: ~170); put likely transcription
  // models first.
  const isSpeechModel = (m: string) => /whisper|asr|transcri|speech|stt|voxtral|parakeet|canary|sensevoice/i.test(m);
  let loadingModels = $state(false);
  let modelsError = $state('');
  let testing = $state(false);
  let testResult = $state<{ text: string; ms: number } | null>(null);
  let testError = $state('');

  Promise.all([api.get<SystemSettings>('/api/admin/settings'), api.get<STTKeyStatus>('/api/admin/stt/key')])
    .then(([st, k]) => {
      s = st;
      key = k;
    })
    .catch((e) => app.error(e));

  const secure = typeof window !== 'undefined' && window.isSecureContext;

  // Unsaved values the admin is trying out; the server fills in the rest.
  function overrides() {
    return { base_url: s?.stt_base_url ?? '', model: s?.stt_model ?? '', language: s?.stt_language ?? '', api_key: keyInput.trim() };
  }

  async function save() {
    if (!s) return;
    try {
      s = await api.put<SystemSettings>('/api/admin/settings', s);
      await app.loadBootstrap();
      app.toast('Saved');
    } catch (e) {
      app.error(e);
      // Undo a toggle the server refused.
      s = await api.get<SystemSettings>('/api/admin/settings').catch(() => s);
    }
  }

  async function saveKey(e: SubmitEvent) {
    e.preventDefault();
    try {
      key = await api.put<STTKeyStatus>('/api/admin/stt/key', { api_key: keyInput });
      keyInput = '';
      editingKey = false;
      app.toast('API key saved (encrypted at rest)');
    } catch (err) {
      app.error(err);
    }
  }

  async function removeKey() {
    if (!confirm('Remove the speech server API key?')) return;
    try {
      await api.del('/api/admin/stt/key');
      key = { configured: false };
    } catch (e) {
      app.error(e);
    }
  }

  async function loadModels() {
    loadingModels = true;
    modelsError = '';
    try {
      const r = await api.post<{ models: string[] }>('/api/admin/stt/models', overrides());
      models = r.models;
      if (!models.length) modelsError = 'The server listed no models. Type the model name instead.';
      else if (s && !s.stt_model) s.stt_model = models.find((m) => /whisper/i.test(m)) ?? models.find(isSpeechModel) ?? models[0];
    } catch (e) {
      modelsError = (e instanceof Error ? e.message : String(e)) + '. You can still type the model name.';
    } finally {
      loadingModels = false;
    }
  }

  async function test() {
    testing = true;
    testResult = null;
    testError = '';
    try {
      testResult = await api.post<{ text: string; ms: number }>('/api/admin/stt/test', overrides());
    } catch (e) {
      testError = e instanceof Error ? e.message : String(e);
    } finally {
      testing = false;
    }
  }
</script>

{#if s && key}
  <div class="flex flex-col gap-4">
    <section class="card flex flex-col gap-4">
      <div class="flex items-start justify-between gap-4">
        <div>
          <h2 class="font-semibold">Speech to text</h2>
          <p class="mt-1 text-sm text-muted">
            Adds a microphone button to the composer. Recordings go to CugaChat, which sends them to your OpenAI-compatible speech
            server and puts the text in the message box so it can be edited before sending.
          </p>
        </div>
        <Toggle bind:checked={s.stt_enabled} label="Speech to text" onchange={save} />
      </div>
      {#if !secure}
        <p class="rounded-lg bg-danger-soft p-3 text-sm text-danger">
          Browsers only allow the microphone on HTTPS (or localhost). This page isn't served over HTTPS, so the mic button stays
          hidden until it is.
        </p>
      {/if}

      <div>
        <label class="label" for="stt-url">Base URL</label>
        <input id="stt-url" class="input font-mono" bind:value={s.stt_base_url} placeholder="http://whisper:8000/v1" />
        <p class="mt-1 text-xs text-muted">
          The part before <code>/audio/transcriptions</code>, usually ending in <code>/v1</code>. Use a local server or a provider
          with zero data retention: audio is sent here.
        </p>
      </div>

      <div>
        <span class="label">API key</span>
        {#if key.configured && !editingKey}
          <div class="flex flex-wrap items-center gap-2">
            <code class="rounded bg-surface-2 px-2 py-1 text-sm">•••• {key.last4}</code>
            <div class="flex-1"></div>
            <button class="btn-outline" onclick={() => (editingKey = true)}>Replace key</button>
            <button class="btn-ghost text-danger" onclick={removeKey}>Remove</button>
          </div>
          <p class="mt-1 text-xs text-muted">The key is encrypted on the server and never sent to browsers.</p>
        {:else}
          <form onsubmit={saveKey} class="flex flex-col gap-2 sm:flex-row">
            <input
              class="input font-mono"
              type="password"
              placeholder="Optional for local servers"
              bind:value={keyInput}
              autocomplete="off"
              required
            />
            <button class="btn-primary shrink-0">Save key</button>
            {#if editingKey}<button type="button" class="btn-ghost" onclick={() => ((editingKey = false), (keyInput = ''))}>Cancel</button>{/if}
          </form>
          <p class="mt-1 text-xs text-muted">Sent as <code>Authorization: Bearer …</code>. Leave empty if the server needs none.</p>
        {/if}
      </div>

      <div>
        <label class="label" for="stt-model">Model</label>
        <div class="flex gap-2">
          <Combobox
            id="stt-model"
            bind:value={s.stt_model}
            options={models}
            suggested={isSpeechModel}
            suggestedLabel="Speech models"
            placeholder="whisper-1"
          />
          <button class="btn-outline shrink-0" onclick={loadModels} disabled={loadingModels}>
            {loadingModels ? 'Loading…' : 'Load models'}
          </button>
        </div>
        {#if modelsError}<p class="mt-1 text-xs text-danger">{modelsError}</p>
        {:else if models.length}<p class="mt-1 text-xs text-muted">{models.length} models available{#if models.some(isSpeechModel)}, speech models first{/if}. Pick one or type a name.</p>{/if}
      </div>

      <div class="grid gap-3 sm:grid-cols-2">
        <div>
          <label class="label" for="stt-lang">Language</label>
          <input id="stt-lang" class="input" bind:value={s.stt_language} placeholder="Detect automatically" maxlength="3" />
          <p class="mt-1 text-xs text-muted">Optional two-letter code, e.g. <code>en</code>. Setting it helps accuracy.</p>
        </div>
        <div>
          <label class="label" for="stt-max">Longest recording (seconds)</label>
          <input id="stt-max" class="input" type="number" min="5" max="600" bind:value={s.stt_max_seconds} />
        </div>
      </div>

      <div>
        {#if testError}<p class="mb-2 text-sm text-danger">{testError}</p>{/if}
        {#if testResult}
          <p class="mb-2 text-sm text-ok">✓ Heard “{testResult.text}” in {testResult.ms} ms</p>
        {/if}
        <div class="flex justify-end gap-2">
          <button class="btn-outline" onclick={test} disabled={testing} title="Transcribes a short built-in clip with these settings">
            {testing ? 'Testing…' : 'Test'}
          </button>
          <button class="btn-primary" onclick={save}>Save</button>
        </div>
      </div>
    </section>
  </div>
{/if}
