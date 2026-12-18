<script lang="ts">
  import { onDestroy } from 'svelte';
  import Combobox from '../../components/Combobox.svelte';
  import Toggle from '../../components/Toggle.svelte';
  import SpeechKey from './SpeechKey.svelte';
  import { api } from '../../lib/api';
  import { app } from '../../lib/app.svelte';
  import { speaker } from '../../lib/speaker.svelte';
  import type { SystemSettings } from '../../lib/types';

  const TEST_ID = 'admin-test';
  const isSpeechModel = (m: string) => /tts|kokoro|piper|speech|voice|orpheus|chatterbox|xtts|csm|dia\b/i.test(m);

  let s = $state<SystemSettings | null>(null);
  let keyInput = $state('');
  let models = $state<string[]>([]);
  let voices = $state<string[]>([]);
  let loadingModels = $state(false);
  let loadingVoices = $state(false);
  let modelsError = $state('');
  let voicesError = $state('');
  let testError = $state('');
  const testing = $derived(speaker.activeId === TEST_ID);

  api
    .get<SystemSettings>('/api/admin/settings')
    .then((st) => (s = st))
    .catch((e) => app.error(e));

  onDestroy(() => {
    if (testing) speaker.stop();
  });

  const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

  // Unsaved values the admin is trying out; the server fills in the rest.
  function overrides() {
    return {
      base_url: s?.tts_base_url ?? '',
      model: s?.tts_model ?? '',
      voice: s?.tts_voice ?? '',
      speed: s?.tts_speed || 1,
      api_key: keyInput.trim(),
    };
  }

  async function save() {
    if (!s) return;
    try {
      // Only this card's fields: the server keeps the rest as they are.
      s = await api.put<SystemSettings>('/api/admin/settings', {
        tts_enabled: s.tts_enabled,
        tts_base_url: s.tts_base_url,
        tts_model: s.tts_model,
        tts_voice: s.tts_voice,
        tts_speed: s.tts_speed || 1,
      });
      await app.loadBootstrap();
      app.toast('Saved');
    } catch (e) {
      app.error(e);
      // Undo a toggle the server refused, keeping what was typed.
      const saved = await api.get<SystemSettings>('/api/admin/settings').catch(() => null);
      if (s && saved) s.tts_enabled = saved.tts_enabled;
    }
  }

  async function loadModels() {
    loadingModels = true;
    modelsError = '';
    try {
      models = (await api.post<{ models: string[] }>('/api/admin/tts/models', overrides())).models;
      if (!models.length) modelsError = 'The server listed no models. Type the model name instead.';
      else if (s && !s.tts_model) s.tts_model = models.find(isSpeechModel) ?? '';
    } catch (e) {
      modelsError = message(e) + '. You can still type the model name.';
    } finally {
      loadingModels = false;
    }
  }

  async function loadVoices() {
    loadingVoices = true;
    voicesError = '';
    try {
      voices = (await api.post<{ voices: string[] }>('/api/admin/tts/voices', overrides())).voices;
      if (!voices.length) voicesError = 'The server listed no voices. Type the voice name instead.';
      else if (s && !s.tts_voice) s.tts_voice = voices[0];
    } catch (e) {
      voicesError = message(e) + '. Not every server lists its voices; you can still type the voice name.';
    } finally {
      loadingVoices = false;
    }
  }

  async function test() {
    if (testing) return speaker.stop();
    testError = '';
    const body = overrides();
    try {
      await speaker.play(TEST_ID, [(signal) => api.audio('/api/admin/tts/test', body, signal)]);
    } catch (e) {
      testError = message(e);
    }
  }
</script>

{#if s}
  <section class="card flex flex-col gap-4">
    <div class="flex items-start justify-between gap-4">
      <div>
        <h2 class="font-semibold">Text to speech</h2>
        <p class="mt-1 text-sm text-muted">
          Adds a speaker button under replies that reads them aloud. CugaChat sends the reply's text to your OpenAI-compatible speech
          server and plays the audio it returns.
        </p>
      </div>
      <Toggle bind:checked={s.tts_enabled} label="Text to speech" onchange={save} />
    </div>

    <div>
      <label class="label" for="tts-url">Base URL</label>
      <input id="tts-url" class="input font-mono" bind:value={s.tts_base_url} placeholder="http://kokoro:8880/v1" />
      <p class="mt-1 text-xs text-muted">
        The part before <code>/audio/speech</code>, usually ending in <code>/v1</code>. Use a local server or a provider with zero data
        retention: the text of replies is sent here.
      </p>
    </div>

    <SpeechKey path="/api/admin/tts/key" label="text to speech" baseUrl={s.tts_base_url} bind:value={keyInput} />

    <div>
      <label class="label" for="tts-model">Model</label>
      <div class="flex gap-2">
        <Combobox
          id="tts-model"
          bind:value={s.tts_model}
          options={models}
          suggested={isSpeechModel}
          suggestedLabel="Speech models"
          placeholder="kokoro"
        />
        <button class="btn-outline shrink-0" onclick={loadModels} disabled={loadingModels}>
          {loadingModels ? 'Loading…' : 'Load models'}
        </button>
      </div>
      {#if modelsError}<p class="mt-1 text-xs text-danger">{modelsError}</p>
      {:else if models.length}<p class="mt-1 text-xs text-muted">{models.length} models available. Pick one or type a name.</p>{/if}
    </div>

    <div>
      <label class="label" for="tts-voice">Voice</label>
      <div class="flex gap-2">
        <Combobox id="tts-voice" bind:value={s.tts_voice} options={voices} listLabel="voices" placeholder="af_heart" />
        <button class="btn-outline shrink-0" onclick={loadVoices} disabled={loadingVoices}>
          {loadingVoices ? 'Loading…' : 'Load voices'}
        </button>
      </div>
      {#if voicesError}<p class="mt-1 text-xs text-danger">{voicesError}</p>
      {:else if voices.length}<p class="mt-1 text-xs text-muted">{voices.length} voices available. Pick one or type a name.</p>{/if}
    </div>

    <div>
      <label class="label" for="tts-speed">Speed</label>
      <input id="tts-speed" class="input sm:max-w-40" type="number" min="0.25" max="4" step="0.05" bind:value={s.tts_speed} />
      <p class="mt-1 text-xs text-muted">1 is normal, 1.5 is half again as fast. Some models ignore it.</p>
    </div>

    <div>
      {#if testError}<p class="mb-2 text-sm text-danger">{testError}</p>{/if}
      <div class="flex justify-end gap-2">
        <button class="btn-outline" onclick={test} title="Speaks a short sentence with these settings">
          {testing ? (speaker.loading ? 'Testing… (stop)' : 'Stop') : 'Test'}
        </button>
        <button class="btn-primary" onclick={save}>Save</button>
      </div>
    </div>
  </section>
{/if}
