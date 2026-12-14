"use client";

import React, { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "@/lib/api/client";
import { isApiError } from "@/lib/api/problem";
import { queryKeys } from "@/lib/api/query-keys";
import { PageHeader } from "@/components/shared/page-header";
import { FormField } from "@/components/shared/form-field";
import {
  ErrorBanner,
  LoadingState,
  SuccessBanner,
} from "@/components/shared/state-views";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";

export default function PlatformSettingsPage() {
  const queryClient = useQueryClient();
  const settingsQuery = useQuery({
    queryKey: queryKeys.platform.settings(),
    queryFn: () => api.getPlatformSettings(),
  });

  const [defaultHoldMinutes, setDefaultHoldMinutes] = useState("10");
  const [lookupRateLimitPerMinute, setLookupRateLimitPerMinute] = useState("10");
  const [allowNewTenantRegistrations, setAllowNewTenantRegistrations] =
    useState(true);
  const [maintenanceBanner, setMaintenanceBanner] = useState("");
  const [saved, setSaved] = useState(false);

  useEffect(() => {
    if (settingsQuery.data) {
      setDefaultHoldMinutes(String(settingsQuery.data.defaultHoldMinutes));
      setLookupRateLimitPerMinute(
        String(settingsQuery.data.lookupRateLimitPerMinute),
      );
      setAllowNewTenantRegistrations(
        settingsQuery.data.allowNewTenantRegistrations,
      );
      setMaintenanceBanner(settingsQuery.data.maintenanceBanner ?? "");
    }
  }, [settingsQuery.data]);

  const saveMutation = useMutation({
    mutationFn: () =>
      api.updatePlatformSettings({
        defaultHoldMinutes: Number(defaultHoldMinutes),
        lookupRateLimitPerMinute: Number(lookupRateLimitPerMinute),
        allowNewTenantRegistrations,
        // Send "" (not null) to clear: the API treats null as "leave unchanged".
        maintenanceBanner: maintenanceBanner.trim(),
      }),
    onSuccess: (updated) => {
      queryClient.setQueryData(queryKeys.platform.settings(), updated);
      setSaved(true);
    },
  });

  if (settingsQuery.isLoading) {
    return <LoadingState label="Loading platform settings…" />;
  }

  if (settingsQuery.error) {
    return (
      <ErrorBanner
        error={settingsQuery.error}
        onRetry={() => settingsQuery.refetch()}
      />
    );
  }

  const fieldErrors = isApiError(saveMutation.error)
    ? saveMutation.error.fieldErrors
    : {};

  return (
    <div className="space-y-6">
      <PageHeader
        title="Platform Settings"
        description="Configure global defaults for holds, lookup throttling, and tenant onboarding."
      />

      {saved && (
        <SuccessBanner
          message="Platform settings saved"
          detail="Changes take effect immediately and have been recorded in the platform audit log."
        />
      )}

      {saveMutation.error && <ErrorBanner error={saveMutation.error} />}

      <Card className="max-w-2xl">
        <CardHeader>
          <CardTitle>Operational Defaults</CardTitle>
          <CardDescription>
            Provisional POC rules default to a 10-minute hold window and rate-limited reservation lookup.
          </CardDescription>
        </CardHeader>
        <CardContent>
          <form
            className="space-y-4"
            onSubmit={(e) => {
              e.preventDefault();
              setSaved(false);
              saveMutation.mutate();
            }}
          >
            <div className="grid gap-4 sm:grid-cols-2">
              <FormField
                id="hold-minutes"
                label="Default hold duration (minutes)"
                required
                error={fieldErrors.defaultHoldMinutes}
              >
                <Input
                  id="hold-minutes"
                  type="number"
                  min={1}
                  max={60}
                  required
                  value={defaultHoldMinutes}
                  onChange={(e) => setDefaultHoldMinutes(e.target.value)}
                  hasError={Boolean(fieldErrors.defaultHoldMinutes)}
                />
              </FormField>

              <FormField
                id="lookup-rate-limit"
                label="Guest lookup rate limit (per min)"
                required
                error={fieldErrors.lookupRateLimitPerMinute}
              >
                <Input
                  id="lookup-rate-limit"
                  type="number"
                  min={1}
                  max={300}
                  required
                  value={lookupRateLimitPerMinute}
                  onChange={(e) => setLookupRateLimitPerMinute(e.target.value)}
                  hasError={Boolean(fieldErrors.lookupRateLimitPerMinute)}
                />
              </FormField>
            </div>

            <FormField
              id="maintenance-banner"
              label="Maintenance notice banner (optional)"
              hint="Displayed across staff portals when non-empty."
              error={fieldErrors.maintenanceBanner}
            >
              <Input
                id="maintenance-banner"
                value={maintenanceBanner}
                onChange={(e) => setMaintenanceBanner(e.target.value)}
                placeholder="Scheduled maintenance window…"
              />
            </FormField>

            <div className="flex items-center gap-2 pt-1">
              <input
                id="allow-registrations"
                type="checkbox"
                checked={allowNewTenantRegistrations}
                onChange={(e) => setAllowNewTenantRegistrations(e.target.checked)}
                className="h-4 w-4 rounded border-input accent-primary"
              />
              <label
                htmlFor="allow-registrations"
                className="text-sm font-medium text-foreground"
              >
                Allow self-service business owner registration
              </label>
            </div>

            <div className="pt-2">
              <Button type="submit" disabled={saveMutation.isPending}>
                {saveMutation.isPending ? "Saving changes…" : "Save platform settings"}
              </Button>
            </div>
          </form>
        </CardContent>
      </Card>
    </div>
  );
}
