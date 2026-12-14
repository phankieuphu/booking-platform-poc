"use client";

import React, { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "@/lib/api/client";
import { hasAnyPermission, hasPermission, PERMISSIONS } from "@/lib/api/permissions";
import { isApiError } from "@/lib/api/problem";
import { queryKeys } from "@/lib/api/query-keys";
import { useSession } from "@/lib/auth/session-context";
import { OperatingPoliciesSection } from "@/components/hotel/operating-policies-section";
import { PageHeader } from "@/components/shared/page-header";
import { FormField } from "@/components/shared/form-field";
import {
  ErrorBanner,
  LoadingState,
  SuccessBanner,
} from "@/components/shared/state-views";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input, Textarea } from "@/components/ui/input";

export default function HotelSettingsPage() {
  const { session, activeProperty, activePropertyId } = useSession();
  const tenantId = session?.tenantId ?? null;
  const queryClient = useQueryClient();

  const canReadTenantSettings = hasAnyPermission(session, [
    PERMISSIONS.TENANT_SETTINGS_READ,
    PERMISSIONS.TENANT_SETTINGS_WRITE,
  ]);
  const canWriteTenantSettings = hasPermission(
    session,
    PERMISSIONS.TENANT_SETTINGS_WRITE,
  );
  const canReadPolicies = hasPermission(session, PERMISSIONS.POLICIES_READ);

  const settingsQuery = useQuery({
    queryKey: queryKeys.tenant.settings(tenantId),
    queryFn: () => api.getTenantSettings(),
    enabled: Boolean(tenantId) && canReadTenantSettings,
  });

  const roomTypesQuery = useQuery({
    queryKey: activePropertyId
      ? queryKeys.property.roomTypes(tenantId, activePropertyId)
      : ["disabled"],
    queryFn: () => api.listRoomTypes(activePropertyId!),
    enabled:
      Boolean(activePropertyId) &&
      canReadPolicies &&
      hasPermission(session, PERMISSIONS.ROOMS_READ),
  });

  const [businessName, setBusinessName] = useState("");
  const [legalName, setLegalName] = useState("");
  const [supportEmail, setSupportEmail] = useState("");
  const [brandPrimaryColor, setBrandPrimaryColor] = useState("#0f4c5c");
  const [logoUrl, setLogoUrl] = useState("");
  const [invoiceFooterText, setInvoiceFooterText] = useState("");
  const [defaultHoldMinutes, setDefaultHoldMinutes] = useState("10");
  const [saved, setSaved] = useState(false);

  useEffect(() => {
    if (settingsQuery.data) {
      setBusinessName(settingsQuery.data.businessName);
      setLegalName(settingsQuery.data.legalName);
      setSupportEmail(settingsQuery.data.supportEmail);
      setBrandPrimaryColor(settingsQuery.data.brandPrimaryColor || "#0f4c5c");
      setLogoUrl(settingsQuery.data.logoUrl ?? "");
      setInvoiceFooterText(settingsQuery.data.invoiceFooterText ?? "");
      setDefaultHoldMinutes(String(settingsQuery.data.defaultHoldMinutes ?? 10));
    }
  }, [settingsQuery.data]);

  const saveMutation = useMutation({
    mutationFn: () =>
      api.updateTenantSettings({
        businessName: businessName.trim(),
        legalName: legalName.trim(),
        supportEmail: supportEmail.trim(),
        brandPrimaryColor,
        // Send "" (not null) to clear: the API treats null as "leave unchanged".
        logoUrl: logoUrl.trim(),
        invoiceFooterText: invoiceFooterText.trim(),
        defaultHoldMinutes: Number(defaultHoldMinutes),
      }),
    onSuccess: (updated) => {
      queryClient.setQueryData(queryKeys.tenant.settings(tenantId), updated);
      setSaved(true);
    },
  });

  if (canReadTenantSettings && settingsQuery.isLoading) {
    return <LoadingState label="Loading tenant branding & settings…" />;
  }

  if (canReadTenantSettings && settingsQuery.error) {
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
        title="Branding, Business &amp; Policy Settings"
        description="Configure tenant identity, guest portal styling, invoice footers, and property operating policies."
      />

      {canReadTenantSettings && (
        <>
          {saved && (
            <SuccessBanner
              message="Branding and business settings updated"
              detail="Public booking pages and newly issued invoices will reflect these settings."
            />
          )}
          {saveMutation.error && <ErrorBanner error={saveMutation.error} />}

          <Card className="max-w-2xl">
            <CardHeader>
              <CardTitle>Organization Profile &amp; Branding</CardTitle>
              <CardDescription>
                Applied across your tenant&apos;s properties and published customer booking pages.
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
                    id="tenant-business-name"
                    label="Business name"
                    required
                    error={fieldErrors.businessName}
                  >
                    <Input
                      id="tenant-business-name"
                      required
                      disabled={!canWriteTenantSettings}
                      value={businessName}
                      onChange={(e) => setBusinessName(e.target.value)}
                      hasError={Boolean(fieldErrors.businessName)}
                    />
                  </FormField>

                  <FormField
                    id="tenant-legal-name"
                    label="Legal entity name"
                    required
                    error={fieldErrors.legalName}
                  >
                    <Input
                      id="tenant-legal-name"
                      required
                      disabled={!canWriteTenantSettings}
                      value={legalName}
                      onChange={(e) => setLegalName(e.target.value)}
                      hasError={Boolean(fieldErrors.legalName)}
                    />
                  </FormField>
                </div>

                <div className="grid gap-4 sm:grid-cols-2">
                  <FormField
                    id="tenant-support-email"
                    label="Guest support email"
                    required
                    error={fieldErrors.supportEmail}
                  >
                    <Input
                      id="tenant-support-email"
                      type="email"
                      required
                      disabled={!canWriteTenantSettings}
                      value={supportEmail}
                      onChange={(e) => setSupportEmail(e.target.value)}
                      hasError={Boolean(fieldErrors.supportEmail)}
                    />
                  </FormField>

                  <FormField
                    id="tenant-hold-mins"
                    label="Default hold window (minutes)"
                    required
                    error={fieldErrors.defaultHoldMinutes}
                  >
                    <Input
                      id="tenant-hold-mins"
                      type="number"
                      min={1}
                      max={60}
                      required
                      disabled={!canWriteTenantSettings}
                      value={defaultHoldMinutes}
                      onChange={(e) => setDefaultHoldMinutes(e.target.value)}
                      hasError={Boolean(fieldErrors.defaultHoldMinutes)}
                    />
                  </FormField>
                </div>

                <div className="grid gap-4 sm:grid-cols-2">
                  <FormField
                    id="tenant-brand-color"
                    label="Brand primary color"
                    error={fieldErrors.brandPrimaryColor}
                  >
                    <div className="flex items-center gap-2">
                      <Input
                        id="tenant-brand-color"
                        type="color"
                        disabled={!canWriteTenantSettings}
                        className="h-9 w-14 p-1"
                        value={brandPrimaryColor}
                        onChange={(e) => setBrandPrimaryColor(e.target.value)}
                      />
                      <Input
                        aria-label="Brand primary color hex value"
                        disabled={!canWriteTenantSettings}
                        value={brandPrimaryColor}
                        onChange={(e) => setBrandPrimaryColor(e.target.value)}
                        className="font-mono"
                      />
                    </div>
                  </FormField>

                  <FormField
                    id="tenant-logo-url"
                    label="Logo URL"
                    error={fieldErrors.logoUrl}
                  >
                    <Input
                      id="tenant-logo-url"
                      type="url"
                      disabled={!canWriteTenantSettings}
                      value={logoUrl}
                      onChange={(e) => setLogoUrl(e.target.value)}
                      placeholder="https://cdn.example.com/logo.png"
                    />
                  </FormField>
                </div>

                <FormField
                  id="tenant-invoice-footer"
                  label="Invoice footer note"
                  hint="Printed on issued invoices (e.g., tax registration or remittance instructions)."
                  error={fieldErrors.invoiceFooterText}
                >
                  <Textarea
                    id="tenant-invoice-footer"
                    disabled={!canWriteTenantSettings}
                    value={invoiceFooterText}
                    onChange={(e) => setInvoiceFooterText(e.target.value)}
                    rows={3}
                  />
                </FormField>

                {canWriteTenantSettings && (
                  <Button type="submit" disabled={saveMutation.isPending}>
                    {saveMutation.isPending ? "Saving settings…" : "Save branding & settings"}
                  </Button>
                )}
              </form>
            </CardContent>
          </Card>
        </>
      )}

      {canReadPolicies && activeProperty && activePropertyId && (
        <section aria-label="Property operating policies" className="space-y-4">
          <OperatingPoliciesSection
            propertyId={activePropertyId}
            propertyName={activeProperty.name}
            currency={activeProperty.currency}
            timeZone={activeProperty.timeZone}
            roomTypes={roomTypesQuery.data?.items ?? []}
          />
        </section>
      )}
    </div>
  );
}
