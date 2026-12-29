// REST client: credentials include (session cookie) + CSRF header on
// mutations. Same-origin /api (vite proxy in dev, reverse proxy in prod).

const CSRF_HEADER = "X-Vesper-CSRF";

export class ApiError extends Error {
  status: number;
  /** Business error code from the body when present (task_failed,
   *  container_not_found, permission denied shape, …). */
  code: string;
  constructor(status: number, message: string, code = "") {
    super(message);
    this.status = status;
    this.code = code;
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
    const obj = data as { error?: string; error_code?: string };
    throw new ApiError(res.status, obj.error ?? res.statusText, obj.error_code ?? "");
  }
  return data as T;
}

export const api = {
  get: <T>(path: string) => request<T>("GET", path),
  post: <T>(path: string, body?: unknown) => request<T>("POST", path, body ?? {}),
  put: <T>(path: string, body?: unknown) => request<T>("PUT", path, body ?? {}),
  patch: <T>(path: string, body?: unknown) => request<T>("PATCH", path, body ?? {}),
  del: <T>(path: string) => request<T>("DELETE", path),
};

export function setCsrfToken(token: string | undefined) {
  (window as unknown as { __vesperCsrf?: string }).__vesperCsrf = token;
}

/** Human message for any thrown error (mutation onError, ErrorState). */
export function errMessage(err: unknown): string {
  if (err instanceof ApiError) {
    if (err.status === 401) return "会话过期，请重新登录";
    if (err.status === 403) return err.message || "权限不足";
    if (err.status === 404) return err.message || "资源不存在";
    return err.message || `请求失败 (${err.status})`;
  }
  if (err instanceof Error) return err.message;
  return String(err);
}