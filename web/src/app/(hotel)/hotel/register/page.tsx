"use client";

import React, { useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Building2 } from "lucide-react";
import { api } from "@/lib/api/client";
import { isApiError } from "@/lib/api/problem";
import { queryKeys } from "@/lib/api/query-keys";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input, SelectInput } from "@/components/ui/input";
import { FormField } from "@/components/shared/form-field";
import { ErrorBanner, SuccessBanner } from "@/components/shared/state-views";

export default function HotelOwnerRegisterPage() {
  const router = useRouter();
  const queryClient = useQueryClient();
  const [businessName, setBusinessName] = useState("");
  const [legalName, setLegalName] = useState("");
  const [ownerFullName, setOwnerFullName] = useState("");
  const [ownerEmail, setOwnerEmail] = useState("");
  const [ownerPassword, setOwnerPassword] = useState("");
  const [defaultCurrency, setDefaultCurrency] = useState("USD");
  const [defaultTimeZone, setDefaultTimeZone] = useState("America/New_York");
  const [registeredInfo, setRegisteredInfo] = useState<{
    tenantId: string;
    businessName: string;
  } | null>(null);

  const registerMutation = useMutation({
    mutationFn: async () => {
      const created = await api.registerBusiness({
        businessName: businessName.trim(),
        legalName: legalName.trim() || undefined,
        ownerFullName: ownerFullName.trim(),
        ownerEmail: ownerEmail.trim(),
        ownerPassword,
        defaultCurrency,
        defaultTimeZone,
      });
      // Establish session immediately if backend supports immediate sign-in
      try {
        const session = await api.createSession({
          email: ownerEmail.trim(),
          password: ownerPassword,
          scope: "hotel",
        });
        queryClient.clear();
        queryClient.setQueryData(queryKeys.me(), session);
        router.push("/hotel/properties");
      } catch {
        setRegisteredInfo({
          tenantId: created.tenantId,
          businessName: created.businessName,
        });
      }
      return created;
    },
  });

  const fieldErrors = isApiError(registerMutation.error)
    ? registerMutation.error.fieldErrors
    : {};

  return (
    <main
      id="main-content"
      className="flex min-h-screen items-center justify-center bg-background p-4"
    >
      <Card className="w-full max-w-lg">
        <CardHeader>
          <div className="mb-2 flex h-10 w-10 items-center justify-center rounded-lg bg-primary/10 text-primary">
            <Building2 className="h-5 w-5" aria-hidden="true" />
          </div>
          <CardTitle>Register Your Hotel Business</CardTitle>
          <CardDescription>
            Create an isolated tenant workspace and owner account. You can add
            properties, room types, rates, and staff right after onboarding.
          </CardDescription>
        </CardHeader>
        <CardContent>
          {registeredInfo ? (
            <div className="space-y-4">
              <SuccessBanner
                message={`Workspace "${registeredInfo.businessName}" created`}
                detail={`Tenant ID: ${registeredInfo.tenantId}. Sign in with your owner credentials to configure your first property.`}
              />
              <Button asChild className="w-full">
                <Link href="/hotel/sign-in">Continue to sign in</Link>
              </Button>
            </div>
          ) : (
            <form
              className="space-y-4"
              onSubmit={(e) => {
                e.preventDefault();
                registerMutation.mutate();
              }}
            >
              {registerMutation.error && (
                <ErrorBanner error={registerMutation.error} />
              )}

              <div className="grid gap-4 sm:grid-cols-2">
                <FormField
                  id="reg-business-name"
                  label="Business / brand name"
                  required
                  error={fieldErrors.businessName}
                >
                  <Input
                    id="reg-business-name"
                    required
                    value={businessName}
                    onChange={(e) => setBusinessName(e.target.value)}
                    hasError={Boolean(fieldErrors.businessName)}
                    placeholder="Harborview Hotels"
                  />
                </FormField>

                <FormField
                  id="reg-legal-name"
                  label="Legal entity name"
                  error={fieldErrors.legalName}
                >
                  <Input
                    id="reg-legal-name"
                    value={legalName}
                    onChange={(e) => setLegalName(e.target.value)}
                    hasError={Boolean(fieldErrors.legalName)}
                    placeholder="Harborview Hospitality LLC"
                  />
                </FormField>
              </div>

              <div className="grid gap-4 sm:grid-cols-2">
                <FormField
                  id="reg-currency"
                  label="Default currency"
                  required
                  error={fieldErrors.defaultCurrency}
                >
                  <SelectInput
                    id="reg-currency"
                    value={defaultCurrency}
                    onChange={(e) => setDefaultCurrency(e.target.value)}
                  >
                    <option value="USD">USD — US Dollar</option>
                    <option value="EUR">EUR — Euro</option>
                    <option value="GBP">GBP — British Pound</option>
                    <option value="JPY">JPY — Japanese Yen</option>
                    <option value="VND">VND — Vietnamese Dong</option>
                    <option value="SGD">SGD — Singapore Dollar</option>
                  </SelectInput>
                </FormField>

                <FormField
                  id="reg-tz"
                  label="Default IANA time zone"
                  required
                  error={fieldErrors.defaultTimeZone}
                >
                  <SelectInput
                    id="reg-tz"
                    value={defaultTimeZone}
                    onChange={(e) => setDefaultTimeZone(e.target.value)}
                  >
                    <option value="America/New_York">America/New_York</option>
                    <option value="America/Los_Angeles">America/Los_Angeles</option>
                    <option value="Europe/London">Europe/London</option>
                    <option value="Europe/Paris">Europe/Paris</option>
                    <option value="Asia/Singapore">Asia/Singapore</option>
                    <option value="Asia/Ho_Chi_Minh">Asia/Ho_Chi_Minh</option>
                    <option value="Asia/Tokyo">Asia/Tokyo</option>
                    <option value="UTC">UTC</option>
                  </SelectInput>
                </FormField>
              </div>

              <FormField
                id="reg-owner-name"
                label="Owner full name"
                required
                error={fieldErrors.ownerFullName}
              >
                <Input
                  id="reg-owner-name"
                  required
                  value={ownerFullName}
                  onChange={(e) => setOwnerFullName(e.target.value)}
                  hasError={Boolean(fieldErrors.ownerFullName)}
                  placeholder="Alex Rivera"
                />
              </FormField>

              <FormField
                id="reg-owner-email"
                label="Owner email"
                required
                error={fieldErrors.ownerEmail}
              >
                <Input
                  id="reg-owner-email"
                  type="email"
                  autoComplete="email"
                  required
                  value={ownerEmail}
                  onChange={(e) => setOwnerEmail(e.target.value)}
                  hasError={Boolean(fieldErrors.ownerEmail)}
                  placeholder="alex@harborview.example"
                />
              </FormField>

              <FormField
                id="reg-owner-password"
                label="Password"
                required
                hint="Minimum 8 characters."
                error={fieldErrors.ownerPassword}
              >
                <Input
                  id="reg-owner-password"
                  type="password"
                  autoComplete="new-password"
                  minLength={8}
                  required
                  value={ownerPassword}
                  onChange={(e) => setOwnerPassword(e.target.value)}
                  hasError={Boolean(fieldErrors.ownerPassword)}
                />
              </FormField>

              <Button
                type="submit"
                className="w-full"
                disabled={registerMutation.isPending}
              >
                {registerMutation.isPending
                  ? "Creating business workspace…"
                  : "Create business account"}
              </Button>

              <div className="flex items-center justify-between pt-2 text-xs text-muted-foreground">
                <Link
                  href="/hotel/sign-in"
                  className="font-medium text-primary hover:underline"
                >
                  Already registered? Sign in
                </Link>
                <Link href="/" className="hover:text-foreground hover:underline">
                  All portals
                </Link>
              </div>
            </form>
          )}
        </CardContent>
      </Card>
    </main>
  );
}
