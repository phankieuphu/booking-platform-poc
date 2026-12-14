"use client";

import { useCallback, useMemo } from "react";
import { usePathname, useRouter, useSearchParams } from "next/navigation";

export function useUrlFilters<T extends Record<string, string>>(defaults: T) {
  const router = useRouter();
  const pathname = usePathname();
  const searchParams = useSearchParams();

  const values = useMemo(() => {
    const out = { ...defaults };
    for (const key of Object.keys(defaults) as Array<keyof T>) {
      const param = searchParams.get(String(key));
      if (param !== null) {
        out[key] = param as T[keyof T];
      }
    }
    return out;
  }, [defaults, searchParams]);

  const setFilters = useCallback(
    (patch: Partial<T>, options?: { resetCursor?: boolean }) => {
      const next = new URLSearchParams(searchParams.toString());
      for (const [k, v] of Object.entries(patch)) {
        if (v === undefined || v === null || v === "" || v === defaults[k]) {
          next.delete(k);
        } else {
          next.set(k, String(v));
        }
      }
      if (options?.resetCursor !== false && !("cursor" in patch)) {
        next.delete("cursor");
      }
      const query = next.toString();
      router.replace(query ? `${pathname}?${query}` : pathname, { scroll: false });
    },
    [defaults, pathname, router, searchParams],
  );

  const resetFilters = useCallback(() => {
    router.replace(pathname, { scroll: false });
  }, [pathname, router]);

  return { values, setFilters, resetFilters };
}
