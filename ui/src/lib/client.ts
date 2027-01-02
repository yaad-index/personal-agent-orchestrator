// The node's API, called from the page pao serves. The session
// cookie pao sets at login carries the identity; every call also sends the
// header that marks it as the UI's own, which a page on another site cannot
// add, so a mutating call cannot be forged from elsewhere.

export class Unauthorized extends Error {
  constructor() {
    super("not signed in");
  }
}

export class APIError extends Error {
  constructor(
    readonly status: number,
    message: string,
  ) {
    super(message);
  }
}

// mustBeOK throws for an answer that is not a success, with the node's reason
// when it gave one.
export async function mustBeOK(res: Response): Promise<void> {
  if (res.status === 401) throw new Unauthorized();
  if (res.ok) return;
  let msg = res.statusText;
  try {
    const j = await res.json();
    if (j && typeof j.error === "string") msg = j.error;
  } catch {
    // not JSON: keep the status text
  }
  throw new APIError(res.status, msg);
}

export function client(base: string) {
  // signal, if given, aborts the request.
  return async function call<T>(method: string, path: string, body?: unknown, signal?: AbortSignal): Promise<T> {
    const headers: Record<string, string> = { "X-Pao-UI": "1" };
    if (body !== undefined) headers["Content-Type"] = "application/json";
    const res = await fetch(base + path, {
      method,
      credentials: "same-origin",
      headers,
      body: body === undefined ? undefined : JSON.stringify(body),
      signal,
    });
    await mustBeOK(res);
    // An answer with no body, such as 204 or 202, has nothing to read.
    const text = await res.text();
    return (text ? JSON.parse(text) : undefined) as T;
  };
}
