// REST client: credentials include (session cookie) + CSRF header on
// mutations. Same-origin /api (vite proxy in dev, reverse proxy in prod).

const CSRF_HEADER = "X-Vesper-CSRF";

export class ApiError extends Error {
  status: number;
  constructor(status: number, message: string) {
    super(message);
    this.status = status;
  }
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = {};
  // CSRF token lives in the auth store; read it lazily to avoid a cycle.
  const csrf = (window as unknown as { __vesperCsrf?: string }).__vesperCsrf;
  if (csrf) headers[CSRF_HEADER] = csrf;
  if (body !== undefined) headers["Content-Type"] = "application/json";
  const res = await fetch(path, {
    method,
    headers,
    credentials: "include",
    body: body !== undefined ? JSON.stringify(body) : undefined,
  });
  if (res.status === 204) return undefined as T;
  const text = await res.text();
  let data: unknown = {};
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = { raw: text };
    }
  }
  if (!res.ok) {
    const err = (data as { error?: string }).error ?? res.statusText;
    throw new ApiError(res.status, err);
  }
  return data as T;
}

export const api = {
  get: <T>(path: string) => request<T>("GET", path),
  post: <T>(path: string, body?: unknown) => request<T>("POST", path, body ?? {}),
  patch: <T>(path: string, body?: unknown) => request<T>("PATCH", path, body ?? {}),
  del: <T>(path: string) => request<T>("DELETE", path),
};

export function setCsrfToken(token: string | undefined) {
  (window as unknown as { __vesperCsrf?: string }).__vesperCsrf = token;
}