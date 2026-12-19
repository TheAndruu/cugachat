export interface UserSettings {
  theme: "system" | "light" | "dark";
  default_model_id: number;
  system_prompt: string;
  web_search: boolean;
}

export interface User {
  id: number;
  username: string;
  display_name: string;
  role: "admin" | "user";
  must_change_password: boolean;
  disabled: boolean;
  settings: UserSettings;
  created_at: number;
}

export interface UserModel {
  id: number;
  label: string;
  name: string;
  /** The provider's name, e.g. "DeepInfra". */
  provider: string;
  zdr: boolean;
  supports_vision: boolean;
  supports_tools: boolean;
  context_length: number;
  /** Per 1M tokens in cents, as charged now (after any discount). */
  input_cents_per_mtok: number;
  output_cents_per_mtok: number;
  cached_input_cents_per_mtok: number;
  discount: number;
  reasoning: ReasoningMode;
  description: string;
}

/** '' = no control, 'effort' = low/medium/high, 'toggle' = also off. */
export type ReasoningMode = "" | "effort" | "toggle";
/** '' = not picked yet: the model's lowest setting (off, or low). */
export type ReasoningEffort = "" | "none" | "low" | "medium" | "high";

/** Older messages condensed for the model, up to and including through_message_id. */
export interface Summary {
  id: number;
  through_message_id: string;
  content: string;
  model_name: string;
  created_at: number;
}

export interface Folder {
  id: number;
  name: string;
  sort_order: number;
}

export interface Conversation {
  id: string;
  folder_id: number | null;
  title: string;
  model_id: number | null;
  system_prompt: string;
  current_leaf_id: string;
  pinned: boolean;
  reasoning_effort: ReasoningEffort;
  created_at: number;
  updated_at: number;
  deleted_at?: number | null;
}

export interface Source {
  title: string;
  url: string;
}

export interface ToolStep {
  tool: "web_search" | "fetch_url" | "summarize" | "skip_links" | string;
  input: string;
  sources?: Source[];
  error?: string;
}

export interface Attachment {
  id: string;
  kind: "image" | "file";
  filename: string;
  mime: string;
  size: number;
  created_at: number;
  /** Rough token estimate of what it adds to a request. */
  tokens: number;
}

/** What the next reply would send to the model (GET /api/context). */
export interface ContextEstimate {
  tokens: number;
  messages: number;
  summarized: number;
  context_length: number;
  budget: number;
}

export type MessageStatus =
  "streaming" | "done" | "stopped" | "error" | "interrupted";

export interface Message {
  id: string;
  conversation_id: string;
  parent_id: string | null;
  role: "user" | "assistant";
  content: string;
  reasoning?: string;
  tool_steps: ToolStep[];
  status: MessageStatus;
  error?: string;
  model_name?: string;
  web_search: boolean;
  created_at: number;
  attachments: Attachment[];
}

export interface Config {
  web_search_enabled: boolean;
  fetch_enabled: boolean;
  default_model_id: number;
  zdr_only: boolean;
  version: string;
  stt_enabled?: boolean;
  stt_max_seconds?: number;
  tts_enabled?: boolean;
}

export interface SearchHit {
  conversation_id: string;
  title: string;
  message_id?: string;
  snippet: string;
  updated_at: number;
}

// --- admin ---

/** What a custom provider's model can do; the server may say, or the admin. */
export interface ModelDetails {
  context_length: number;
  supports_tools: boolean;
  supports_vision: boolean;
  reasoning: ReasoningMode;
  input_cents_per_mtok: number;
  output_cents_per_mtok: number;
  cached_input_cents_per_mtok: number;
}
export type ModelDetail = keyof ModelDetails;
/** Changes to a model; `reset` returns details to what the server said. */
export type ModelPatch = Partial<ModelDetails> & { enabled?: boolean; display_name?: string; reset?: ModelDetail[] };

export interface AdminModel {
  id: number;
  provider: string;
  name: string;
  display_name: string;
  description: string;
  enabled: boolean;
  zdr: boolean;
  available: boolean;
  deprecated: boolean;
  replaced_by: string;
  supports_tools: boolean;
  supports_vision: boolean;
  context_length: number;
  input_cents_per_mtok: number;
  output_cents_per_mtok: number;
  discount: number;
  cached_input_cents_per_mtok: number;
  provider_configured: boolean;
  /** On a server the admin added: ZDR-only doesn't apply, and details are editable. */
  custom: boolean;
  /** The admin typed its name. */
  manual: boolean;
  /** What a custom provider's server said about it. */
  detected: Partial<ModelDetails> & { max_context_length?: number };
  /** Details the admin set instead. */
  edited: ModelDetail[];
  reasoning: ReasoningMode;
  flag: string;
  synced_at: number;
}

export interface SystemSettings {
  zdr_only: boolean;
  web_search_enabled: boolean;
  searxng_url: string;
  search_results: number;
  safe_search: number;
  max_tool_rounds: number;
  fetch_enabled: boolean;
  title_model_id: number;
  default_model_id: number;
  stt_enabled: boolean;
  stt_base_url: string;
  stt_model: string;
  stt_language: string;
  stt_max_seconds: number;
  tts_enabled: boolean;
  tts_base_url: string;
  tts_model: string;
  tts_voice: string;
  tts_speed: number;
}

export interface SpeechKeyStatus {
  configured: boolean;
  last4?: string;
  updated_at?: number;
  /** The only server the key is sent to. */
  server?: string;
}

export interface UsageRow {
  user_id: number;
  username: string;
  provider: string;
  provider_name: string;
  model_name: string;
  requests: number;
  prompt_tokens: number;
  completion_tokens: number;
  cost_cents: number;
}

export interface EngineStats {
  name: string;
  enabled: boolean;
  requests: number;
  results: number; // typical (median) per search
  seconds: number; // typical (median) per search
  reliability: number; // percent
  errors: { kind: string; message: string; percent: number }[];
}

export interface SearchStats {
  engines: EngineStats[];
  metrics_available: boolean;
}

export interface ProviderStatus {
  id: string;
  name: string;
  key_help: string;
  zdr_note: string;
  /** An OpenAI-compatible server the admin added. */
  custom: boolean;
  /** Which kind of server; see providerKinds.ts. */
  kind?: string;
  base_url?: string;
  configured: boolean;
  has_key: boolean;
  last4?: string;
  updated_at?: number;
}
