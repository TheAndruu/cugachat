export class ApiError extends Error {
  constructor(
    public status: number,
    message: string,
    public code?: string,
  ) {
    super(message);
  }
}

// Called on 401 so the app can return to the sign-in screen.
let onUnauthorized: (() => void) | null = null;
let onPasswordChangeRequired: (() => void) | null = null;
export function setAuthHandlers(unauth: () => void, pwChange: () => void) {
  onUnauthorized = unauth;
  onPasswordChangeRequired = pwChange;
}

// Sends a request and returns the reply if it succeeded; throws ApiError if not.
async function send(method: string, path: string, body?: unknown, signal?: AbortSignal): Promise<Response> {
  const headers: Record<string, string> = { 'X-CugaChat': '1' };
  let payload: BodyInit | undefined;
  if (body instanceof FormData) {
    payload = body;
  } else if (body !== undefined) {
    headers['Content-Type'] = 'application/json';
    payload = JSON.stringify(body);
  }
  let res: Response;
  try {
    res = await fetch(path, { method, headers, body: payload, credentials: 'same-origin', signal });
  } catch (e) {
    if (signal?.aborted) throw e;
    throw new ApiError(0, "Can't reach the server. Check your connection.");
  }
  if (!res.ok) {
    const data = await res.json().catch(() => ({}));
    const err = new ApiError(res.status, data.error || `Request failed (${res.status})`, data.code);
    if (res.status === 401 && !path.startsWith('/api/login') && !path.startsWith('/api/setup')) onUnauthorized?.();
    if (err.code === 'password_change_required') onPasswordChangeRequired?.();
    throw err;
  }
  return res;
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await send(method, path, body);
  if (res.status === 204) return undefined as T;
  return (await res.json().catch(() => ({}))) as T;
}

export const api = {
  get: <T>(path: string) => request<T>('GET', path),
  post: <T>(path: string, body?: unknown) => request<T>('POST', path, body ?? {}),
  put: <T>(path: string, body?: unknown) => request<T>('PUT', path, body ?? {}),
  patch: <T>(path: string, body?: unknown) => request<T>('PATCH', path, body ?? {}),
  del: <T>(path: string) => request<T>('DELETE', path),
  /** For endpoints that answer with audio. */
  audio: (path: string, body: unknown, signal?: AbortSignal) => send('POST', path, body, signal).then((r) => r.blob()),
  upload: <T>(path: string, form: FormData) => request<T>('POST', path, form),
};
