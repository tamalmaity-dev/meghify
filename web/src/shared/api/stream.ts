import { ApiError } from "@/lib/api";

/**
 * Authenticated streaming fetch helper for log tails and SSE endpoints.
 * Ensures cookies are always sent and HTTP errors throw a typed `ApiError`.
 */
export async function fetchStream(
  path: string,
  options: { signal?: AbortSignal; headers?: HeadersInit } = {},
): Promise<Response> {
  const response = await fetch(path, {
    credentials: "same-origin",
    signal: options.signal,
    headers: options.headers,
  });
  if (!response.ok) {
    const text = await response.text().catch(() => "");
    let message = response.statusText || `HTTP ${response.status}`;
    if (text) {
      try {
        const parsed = JSON.parse(text) as { error?: string; message?: string };
        message = parsed.error || parsed.message || text;
      } catch {
        message = text;
      }
    }
    throw new ApiError(response.status, message);
  }
  return response;
}
