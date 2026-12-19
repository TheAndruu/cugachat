// The kinds of server an admin can add; the IDs match provider/custom/detect.go.
export interface ProviderKind {
  id: string;
  name: string;
  /** Shown under the name in the "Add provider" menu. */
  summary: string;
  /** Filled in for online services, which have one address. */
  url?: string;
  placeholder: string;
  /** For local servers: an example address on CugaChat's own Docker network. */
  dockerUrl?: string;
  needsKey?: boolean;
  /** What to know before adding it. */
  hint: string;
}

export const providerKinds: ProviderKind[] = [
  {
    id: 'openrouter',
    name: 'OpenRouter',
    summary: 'Models from many companies, with one key',
    url: 'https://openrouter.ai/api/v1',
    placeholder: 'https://openrouter.ai/api/v1',
    needsKey: true,
    hint: 'Create a key at openrouter.ai. It passes chats on to the company running each model.',
  },
  {
    id: 'ollama',
    name: 'Ollama',
    summary: 'On your own computer',
    placeholder: 'http://192.168.1.50:11434',
    dockerUrl: 'http://ollama:11434',
    hint: 'Set OLLAMA_HOST=0.0.0.0 on its computer so CugaChat can connect.',
  },
  {
    id: 'lmstudio',
    name: 'LM Studio',
    summary: 'On your own computer',
    placeholder: 'http://192.168.1.50:1234',
    dockerUrl: 'http://lmstudio:1234',
    hint: 'Start its server and let it accept connections from your network.',
  },
  {
    id: 'llamacpp',
    name: 'llama.cpp',
    summary: 'llama-server on your own computer',
    placeholder: 'http://192.168.1.50:8080',
    dockerUrl: 'http://llamacpp:8080',
    hint: 'Start llama-server with --host 0.0.0.0 so CugaChat can connect.',
  },
  {
    id: 'vllm',
    name: 'vLLM',
    summary: 'On your own server',
    placeholder: 'http://192.168.1.50:8000',
    dockerUrl: 'http://vllm:8000',
    hint: 'It only reports the context window; set what else its models can do yourself.',
  },
  {
    id: 'openai',
    name: 'Other OpenAI-compatible server',
    summary: 'Anything else; you fill in what its models can do',
    placeholder: 'http://192.168.1.50:8000/v1',
    dockerUrl: 'http://my-server:8000/v1',
    hint: '',
  },
];

export const otherKind = providerKinds[providerKinds.length - 1];

export function kindOf(id?: string): ProviderKind {
  return providerKinds.find((k) => k.id === id) ?? otherKind;
}
