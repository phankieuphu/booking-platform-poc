"use client";

import React, {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "@/lib/api/client";
import { isApiError } from "@/lib/api/problem";
import { queryKeys } from "@/lib/api/query-keys";
import type { AssignedProperty, SessionMeResponse, UUID } from "@/lib/api/types";

interface SessionContextValue {
  session: SessionMeResponse | null;
  isLoading: boolean;
  error: unknown;
  activeProperty: AssignedProperty | null;
  activePropertyId: UUID | null;
  setActivePropertyId: (propertyId: UUID) => void;
  refreshSession: () => Promise<void>;
  signOut: () => Promise<void>;
}

const SessionContext = createContext<SessionContextValue | undefined>(undefined);
const PROPERTY_STORAGE_KEY = "hotel_portal_active_property_id";

export function SessionProvider({ children }: { children: React.ReactNode }) {
  const queryClient = useQueryClient();
  const previousIdentityRef = useRef<string | null>(null);
  const previousTenantRef = useRef<string | null>(null);
  const [selectedPropertyId, setSelectedPropertyId] = useState<UUID | null>(null);

  const meQuery = useQuery({
    queryKey: queryKeys.me(),
    queryFn: async () => {
      try {
        return await api.getMe();
      } catch (err) {
        if (isApiError(err) && err.status === 401) {
          return null;
        }
        throw err;
      }
    },
    retry: false,
    staleTime: 60_000,
  });

  const session = meQuery.data ?? null;

  // Clear private cached data whenever identity or tenant switches
  useEffect(() => {
    const nextIdentity = session?.identityId ?? null;
    const nextTenant = session?.tenantId ?? null;

    if (
      (previousIdentityRef.current !== null &&
        previousIdentityRef.current !== nextIdentity) ||
      (previousTenantRef.current !== null &&
        previousTenantRef.current !== nextTenant)
    ) {
      queryClient.removeQueries({
        predicate: (query) => query.queryKey[0] !== "auth" && query.queryKey[0] !== "public",
      });
    }

    previousIdentityRef.current = nextIdentity;
    previousTenantRef.current = nextTenant;
  }, [session?.identityId, session?.tenantId, queryClient]);

  // Restore stored property if authorized for this user
  useEffect(() => {
    if (!session || session.assignedProperties.length === 0) {
      setSelectedPropertyId(null);
      return;
    }
    const stored =
      typeof window !== "undefined"
        ? window.localStorage.getItem(PROPERTY_STORAGE_KEY)
        : null;
    const validStored = session.assignedProperties.find(
      (p) => p.propertyId === stored,
    );
    if (validStored) {
      setSelectedPropertyId(validStored.propertyId);
    } else if (
      !selectedPropertyId ||
      !session.assignedProperties.some((p) => p.propertyId === selectedPropertyId)
    ) {
      setSelectedPropertyId(session.assignedProperties[0].propertyId);
    }
  }, [session, selectedPropertyId]);

  const setActivePropertyId = useCallback(
    (propertyId: UUID) => {
      setSelectedPropertyId(propertyId);
      if (typeof window !== "undefined") {
        window.localStorage.setItem(PROPERTY_STORAGE_KEY, propertyId);
      }
    },
    [],
  );

  const refreshSession = useCallback(async () => {
    await queryClient.invalidateQueries({ queryKey: queryKeys.me() });
  }, [queryClient]);

  const signOut = useCallback(async () => {
    try {
      await api.deleteSession();
    } finally {
      if (typeof window !== "undefined") {
        window.localStorage.removeItem(PROPERTY_STORAGE_KEY);
      }
      queryClient.clear();
      queryClient.setQueryData(queryKeys.me(), null);
      setSelectedPropertyId(null);
    }
  }, [queryClient]);

  const activeProperty = useMemo(() => {
    if (!session || !selectedPropertyId) return null;
    return (
      session.assignedProperties.find((p) => p.propertyId === selectedPropertyId) ??
      session.assignedProperties[0] ??
      null
    );
  }, [session, selectedPropertyId]);

  const value = useMemo<SessionContextValue>(
    () => ({
      session,
      isLoading: meQuery.isLoading,
      error: meQuery.error,
      activeProperty,
      activePropertyId: activeProperty?.propertyId ?? null,
      setActivePropertyId,
      refreshSession,
      signOut,
    }),
    [
      session,
      meQuery.isLoading,
      meQuery.error,
      activeProperty,
      setActivePropertyId,
      refreshSession,
      signOut,
    ],
  );

  return (
    <SessionContext.Provider value={value}>{children}</SessionContext.Provider>
  );
}

export function useSession(): SessionContextValue {
  const ctx = useContext(SessionContext);
  if (!ctx) {
    throw new Error("useSession must be used within a SessionProvider");
  }
  return ctx;
}
