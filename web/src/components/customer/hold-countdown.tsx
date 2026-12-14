"use client";

import React, { useEffect, useState } from "react";
import { Clock, AlertTriangle } from "lucide-react";
import { formatCountdown } from "@/lib/format";
import { cn } from "@/lib/utils";

export function HoldCountdown({
  expiresAt,
  onExpire,
  className,
}: {
  expiresAt: string;
  onExpire?: () => void;
  className?: string;
}) {
  const [remainingMs, setRemainingMs] = useState<number>(() =>
    Math.max(0, Date.parse(expiresAt) - Date.now()),
  );

  useEffect(() => {
    const target = Date.parse(expiresAt);
    let expiredNotified = false;
    let timer: number | undefined;

    const update = () => {
      const next = Math.max(0, target - Date.now());
      setRemainingMs(next);
      if (next === 0) {
        if (timer !== undefined) {
          window.clearInterval(timer);
          timer = undefined;
        }
        if (!expiredNotified) {
          expiredNotified = true;
          onExpire?.();
        }
      }
    };

    update();
    if (!expiredNotified) {
      timer = window.setInterval(update, 1000);
    }
    return () => {
      if (timer !== undefined) {
        window.clearInterval(timer);
      }
    };
  }, [expiresAt, onExpire]);

  const expired = remainingMs <= 0;
  const urgent = !expired && remainingMs <= 120_000;

  return (
    <div
      role="status"
      aria-live="polite"
      className={cn(
        "flex items-center gap-2 rounded-md border px-3 py-2 text-sm font-medium",
        expired
          ? "border-rose-300 bg-rose-50 text-rose-900"
          : urgent
            ? "border-amber-300 bg-amber-50 text-amber-900"
            : "border-sky-200 bg-sky-50 text-sky-900",
        className,
      )}
    >
      {expired ? (
        <>
          <AlertTriangle className="h-4 w-4 shrink-0" aria-hidden="true" />
          <span>Your room hold has expired. Recheck availability to continue.</span>
        </>
      ) : (
        <>
          <Clock className="h-4 w-4 shrink-0" aria-hidden="true" />
          <span>
            Rooms held for{" "}
            <strong className="font-mono">{formatCountdown(remainingMs)}</strong>
          </span>
        </>
      )}
    </div>
  );
}
