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
import { Input } from "@/components/ui/input";
import { FormField } from "@/components/shared/form-field";
import { ErrorBanner } from "@/components/shared/state-views";

export default function HotelSignInPage() {
  const router = useRouter();
  const queryClient = useQueryClient();
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");

  const signInMutation = useMutation({
    mutationFn: () =>
      api.createSession({ email: email.trim(), password, scope: "hotel" }),
    onSuccess: (me) => {
      queryClient.clear();
      queryClient.setQueryData(queryKeys.me(), me);
      router.push("/hotel/dashboard");
    },
  });

  const fieldErrors = isApiError(signInMutation.error)
    ? signInMutation.error.fieldErrors
    : {};

  return (
    <main
      id="main-content"
      className="flex min-h-screen items-center justify-center bg-background p-4"
    >
      <Card className="w-full max-w-md">
        <CardHeader>
          <div className="mb-2 flex h-10 w-10 items-center justify-center rounded-lg bg-primary/10 text-primary">
            <Building2 className="h-5 w-5" aria-hidden="true" />
          </div>
          <CardTitle>Hotel Management Sign In</CardTitle>
          <CardDescription>
            Sign in with your assigned hotel staff credentials.
          </CardDescription>
        </CardHeader>
        <CardContent>
          <form
            className="space-y-4"
            onSubmit={(e) => {
              e.preventDefault();
              signInMutation.mutate();
            }}
          >
            {signInMutation.error && <ErrorBanner error={signInMutation.error} />}
            <FormField
              id="hotel-email"
              label="Work email"
              required
              error={fieldErrors.email}
            >
              <Input
                id="hotel-email"
                type="email"
                autoComplete="email"
                required
                value={email}
                onChange={(e) => setEmail(e.target.value)}
                hasError={Boolean(fieldErrors.email)}
                placeholder="owner@grandharbor.example"
              />
            </FormField>

            <FormField
              id="hotel-password"
              label="Password"
              required
              error={fieldErrors.password}
            >
              <Input
                id="hotel-password"
                type="password"
                autoComplete="current-password"
                required
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                hasError={Boolean(fieldErrors.password)}
              />
            </FormField>

            <Button
              type="submit"
              className="w-full"
              disabled={signInMutation.isPending}
            >
              {signInMutation.isPending ? "Signing in…" : "Sign in"}
            </Button>

            <div className="flex flex-wrap items-center justify-between gap-2 pt-2 text-xs text-muted-foreground">
              <Link
                href="/hotel/register"
                className="font-medium text-primary hover:underline"
              >
                Register a new hotel business
              </Link>
              <Link href="/" className="hover:text-foreground hover:underline">
                All portals
              </Link>
            </div>
          </form>
        </CardContent>
      </Card>
    </main>
  );
}
