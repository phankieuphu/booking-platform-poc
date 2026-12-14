import type { ProblemDetails } from "@/lib/api/types";

export type RecoveryStrategy =
  | "reauthenticate"
  | "fix_fields"
  | "refresh_state"
  | "recheck_availability"
  | "retry_later"
  | "contact_admin";

export class ApiError extends Error {
  public readonly status: number;
  public readonly code: string;
  public readonly detail: string;
  public readonly requestId?: string;
  public readonly fieldErrors: Record<string, string>;
  public readonly problem: ProblemDetails;

  constructor(problem: ProblemDetails) {
    super(problem.detail || problem.title || `API error (${problem.status})`);
    this.name = "ApiError";
    this.status = problem.status;
    this.code = problem.code || "UNKNOWN_ERROR";
    this.detail = problem.detail || "An unexpected error occurred.";
    this.requestId = problem.requestId;
    this.problem = problem;
    this.fieldErrors = normalizeFieldErrors(problem.fieldErrors);
  }

  get recovery(): RecoveryStrategy {
    if (this.status === 401) return "reauthenticate";
    if (this.status === 403) return "contact_admin";
    if (this.status === 422) return "fix_fields";
    if (this.status === 429) return "retry_later";
    if (
      this.code === "HOLD_EXPIRED" ||
      this.code === "INVENTORY_UNAVAILABLE" ||
      this.code === "ROOM_UNAVAILABLE"
    ) {
      return "recheck_availability";
    }
    if (this.status === 409) return "refresh_state";
    return "retry_later";
  }

  get requiresStateRefresh(): boolean {
    return (
      this.recovery === "refresh_state" ||
      this.recovery === "recheck_availability"
    );
  }
}

export function normalizeFieldErrors(
  raw: ProblemDetails["fieldErrors"],
): Record<string, string> {
  if (!raw) return {};
  if (Array.isArray(raw)) {
    const out: Record<string, string> = {};
    for (const entry of raw) {
      if (entry.field && entry.message) {
        out[entry.field] = out[entry.field]
          ? `${out[entry.field]}; ${entry.message}`
          : entry.message;
      }
    }
    return out;
  }
  const out: Record<string, string> = {};
  for (const [key, value] of Object.entries(raw)) {
    out[key] = Array.isArray(value) ? value.join("; ") : value;
  }
  return out;
}

export function isApiError(error: unknown): error is ApiError {
  return error instanceof ApiError;
}

export function getErrorMessage(error: unknown): string {
  if (isApiError(error)) {
    return error.detail;
  }
  if (error instanceof Error) {
    return error.message;
  }
  return "Something went wrong. Please try again.";
}
