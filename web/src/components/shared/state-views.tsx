import React from "react";
import { AlertCircle, CheckCircle2, Inbox, Loader2, RefreshCw } from "lucide-react";
import { Button } from "@/components/ui/button";
import { getErrorMessage, isApiError } from "@/lib/api/problem";
import { cn } from "@/lib/utils";

export function LoadingState({
  label = "Loading…",
  className,
}: {
  label?: string;
  className?: string;
}) {
  return (
    <div
      role="status"
      aria-live="polite"
      className={cn(
        "flex flex-col items-center justify-center gap-3 rounded-lg border border-border bg-card p-10 text-center text-muted-foreground",
        className,
      )}
    >
      <Loader2 className="h-6 w-6 animate-spin text-primary" aria-hidden="true" />
      <p className="text-sm font-medium">{label}</p>
    </div>
  );
}

export function EmptyState({
  title,
  description,
  action,
  icon,
  className,
}: {
  title: string;
  description?: string;
  action?: React.ReactNode;
  icon?: React.ReactNode;
  className?: string;
}) {
  return (
    <div
      className={cn(
        "flex flex-col items-center justify-center gap-2 rounded-lg border border-dashed border-border bg-card p-10 text-center",
        className,
      )}
    >
      <div className="rounded-full bg-secondary p-3 text-muted-foreground">
        {icon ?? <Inbox className="h-5 w-5" aria-hidden="true" />}
      </div>
      <h3 className="mt-1 text-base font-semibold text-foreground">{title}</h3>
      {description && (
        <p className="max-w-md text-sm text-muted-foreground">{description}</p>
      )}
      {action && <div className="mt-3">{action}</div>}
    </div>
  );
}

export function ErrorBanner({
  error,
  title,
  onRetry,
  retryLabel = "Retry",
  className,
}: {
  error: unknown;
  title?: string;
  onRetry?: () => void;
  retryLabel?: string;
  className?: string;
}) {
  if (!error) return null;
  const apiErr = isApiError(error) ? error : null;
  const message = getErrorMessage(error);

  return (
    <div
      role="alert"
      className={cn(
        "flex flex-col gap-3 rounded-lg border border-rose-200 bg-rose-50 p-4 text-rose-900 sm:flex-row sm:items-start sm:justify-between",
        className,
      )}
    >
      <div className="flex items-start gap-3">
        <AlertCircle className="mt-0.5 h-5 w-5 shrink-0 text-rose-700" aria-hidden="true" />
        <div className="space-y-1 text-sm">
          <p className="font-semibold">
            {title ??
              (apiErr?.requiresStateRefresh
                ? "State changed on server — refresh required"
                : "Request could not be completed")}
          </p>
          <p>{message}</p>
          {apiErr && (
            <p className="text-xs text-rose-700">
              Code: <span className="font-mono">{apiErr.code}</span>
              {apiErr.requestId && (
                <>
                  {" · "}Request ID:{" "}
                  <span className="font-mono">{apiErr.requestId}</span>
                </>
              )}
            </p>
          )}
        </div>
      </div>
      {onRetry && (
        <Button
          variant="outline"
          size="sm"
          onClick={onRetry}
          className="shrink-0 border-rose-300 bg-white text-rose-900 hover:bg-rose-100"
        >
          <RefreshCw className="h-3.5 w-3.5" aria-hidden="true" />
          {apiErr?.requiresStateRefresh ? "Refresh data" : retryLabel}
        </Button>
      )}
    </div>
  );
}

export function SuccessBanner({
  message,
  detail,
  className,
}: {
  message: string;
  detail?: string;
  className?: string;
}) {
  return (
    <div
      role="status"
      aria-live="polite"
      className={cn(
        "flex items-start gap-3 rounded-lg border border-emerald-200 bg-emerald-50 p-4 text-sm text-emerald-900",
        className,
      )}
    >
      <CheckCircle2 className="mt-0.5 h-5 w-5 shrink-0 text-emerald-700" aria-hidden="true" />
      <div className="space-y-0.5">
        <p className="font-semibold">{message}</p>
        {detail && <p className="text-emerald-800">{detail}</p>}
      </div>
    </div>
  );
}

export function PendingMutationBanner({
  label,
}: {
  label: string;
}) {
  return (
    <div
      role="status"
      aria-live="polite"
      className="flex items-center gap-2.5 rounded-lg border border-amber-200 bg-amber-50 px-4 py-3 text-sm text-amber-900"
    >
      <Loader2 className="h-4 w-4 animate-spin text-amber-700" aria-hidden="true" />
      <span>{label}</span>
    </div>
  );
}
