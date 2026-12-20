import { ApiError } from "@/lib/api";

/** Extracts a user-facing message from any thrown API or runtime error. */
export function errorMessage(error: unknown, fallback = "Something went wrong"): string {
  if (error instanceof ApiError) return error.message;
  if (error instanceof Error && error.message) return error.message;
  return fallback;
}
