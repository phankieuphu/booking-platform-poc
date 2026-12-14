"use client";

import React, { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Search, UserPlus } from "lucide-react";
import { api } from "@/lib/api/client";
import { queryKeys } from "@/lib/api/query-keys";
import type { GuestSummary } from "@/lib/api/types";
import { useSession } from "@/lib/auth/session-context";
import { PageHeader } from "@/components/shared/page-header";
import { FormField } from "@/components/shared/form-field";
import {
  EmptyState,
  ErrorBanner,
  LoadingState,
  SuccessBanner,
} from "@/components/shared/state-views";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input, Textarea } from "@/components/ui/input";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";

export default function HotelGuestsPage() {
  const { session, activePropertyId } = useSession();
  const tenantId = session?.tenantId ?? null;
  const queryClient = useQueryClient();

  const [search, setSearch] = useState("");
  const [dialogOpen, setDialogOpen] = useState(false);
  const [editingGuest, setEditingGuest] = useState<GuestSummary | null>(null);
  const [firstName, setFirstName] = useState("");
  const [lastName, setLastName] = useState("");
  const [email, setEmail] = useState("");
  const [phone, setPhone] = useState("");
  const [preferences, setPreferences] = useState("");
  const [notice, setNotice] = useState<string | null>(null);

  const guestsQuery = useQuery({
    queryKey: activePropertyId
      ? queryKeys.property.guests(tenantId, activePropertyId, {
          q: search || undefined,
        })
      : ["disabled"],
    queryFn: () =>
      api.listGuests(activePropertyId!, { q: search || undefined, limit: 50 }),
    enabled: Boolean(activePropertyId),
  });

  const saveMutation = useMutation({
    mutationFn: () => {
      if (editingGuest) {
        return api.updateGuest(activePropertyId!, editingGuest.guestId, {
          firstName: firstName.trim(),
          lastName: lastName.trim(),
          email: email.trim(),
          // "" clears a field; null would be ignored by the API.
          phone: phone.trim(),
          preferences: preferences.trim(),
        });
      }
      return api.createGuest(activePropertyId!, {
        firstName: firstName.trim(),
        lastName: lastName.trim(),
        email: email.trim(),
        phone: phone.trim() || undefined,
        preferences: preferences.trim() || undefined,
      });
    },
    onSuccess: () => {
      setDialogOpen(false);
      setNotice(editingGuest ? "Guest profile updated." : "Guest profile added.");
      queryClient.invalidateQueries({
        queryKey: ["tenant", tenantId, "property", activePropertyId!, "guests"],
      });
    },
  });

  if (!activePropertyId) {
    return <EmptyState title="Select a property to manage guests" />;
  }

  const guests = guestsQuery.data?.items ?? [];

  const openModal = (guest?: GuestSummary) => {
    setEditingGuest(guest ?? null);
    setFirstName(guest?.firstName ?? "");
    setLastName(guest?.lastName ?? "");
    setEmail(guest?.email ?? "");
    setPhone(guest?.phone ?? "");
    setPreferences(guest?.preferences ?? "");
    saveMutation.reset();
    setDialogOpen(true);
  };

  return (
    <div className="space-y-5">
      <PageHeader
        title="Guest Directory"
        description="Search guest profiles, stay counts, and recorded preferences."
        actions={
          <Button onClick={() => openModal()}>
            <UserPlus className="h-4 w-4" aria-hidden="true" />
            Add Guest
          </Button>
        }
      />

      {notice && <SuccessBanner message={notice} />}

      <div className="rounded-lg border border-border bg-card p-4">
        <label htmlFor="guest-search" className="sr-only">
          Search guests
        </label>
        <div className="relative">
          <Search
            className="pointer-events-none absolute left-2.5 top-2.5 h-4 w-4 text-muted-foreground"
            aria-hidden="true"
          />
          <Input
            id="guest-search"
            className="pl-8"
            placeholder="Search by name, email, or phone…"
            value={search}
            onChange={(e) => setSearch(e.target.value)}
          />
        </div>
      </div>

      {guestsQuery.isLoading ? (
        <LoadingState label="Loading guests…" />
      ) : guestsQuery.error ? (
        <ErrorBanner
          error={guestsQuery.error}
          onRetry={() => guestsQuery.refetch()}
        />
      ) : guests.length === 0 ? (
        <EmptyState
          title="No guest profiles found"
          action={<Button onClick={() => openModal()}>Add guest profile</Button>}
        />
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Guest</TableHead>
              <TableHead>Contact</TableHead>
              <TableHead>Preferences</TableHead>
              <TableHead>Stays</TableHead>
              <TableHead className="text-right">Action</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {guests.map((g) => (
              <TableRow key={g.guestId}>
                <TableCell className="font-medium">
                  {g.firstName} {g.lastName}
                </TableCell>
                <TableCell className="text-xs">
                  <div>{g.email}</div>
                  {g.phone && (
                    <div className="text-muted-foreground">{g.phone}</div>
                  )}
                </TableCell>
                <TableCell className="max-w-xs truncate text-xs text-muted-foreground">
                  {g.preferences || "—"}
                </TableCell>
                <TableCell>{g.stayCount}</TableCell>
                <TableCell className="text-right">
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={() => openModal(g)}
                  >
                    Edit
                  </Button>
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}

      <Dialog open={dialogOpen} onOpenChange={setDialogOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>
              {editingGuest ? "Edit Guest Profile" : "Add Guest Profile"}
            </DialogTitle>
          </DialogHeader>
          <form
            className="space-y-4"
            onSubmit={(e) => {
              e.preventDefault();
              saveMutation.mutate();
            }}
          >
            {saveMutation.error && <ErrorBanner error={saveMutation.error} />}
            <div className="grid gap-3 sm:grid-cols-2">
              <FormField id="g-first" label="First name" required>
                <Input
                  id="g-first"
                  required
                  value={firstName}
                  onChange={(e) => setFirstName(e.target.value)}
                />
              </FormField>
              <FormField id="g-last" label="Last name" required>
                <Input
                  id="g-last"
                  required
                  value={lastName}
                  onChange={(e) => setLastName(e.target.value)}
                />
              </FormField>
            </div>
            <FormField id="g-email" label="Email" required>
              <Input
                id="g-email"
                type="email"
                required
                value={email}
                onChange={(e) => setEmail(e.target.value)}
              />
            </FormField>
            <FormField id="g-phone" label="Phone">
              <Input
                id="g-phone"
                value={phone}
                onChange={(e) => setPhone(e.target.value)}
              />
            </FormField>
            <FormField id="g-pref" label="Stay preferences">
              <Textarea
                id="g-pref"
                rows={3}
                value={preferences}
                onChange={(e) => setPreferences(e.target.value)}
                placeholder="High floor, hypoallergenic pillows, quiet room…"
              />
            </FormField>
            <DialogFooter>
              <Button
                variant="outline"
                onClick={() => setDialogOpen(false)}
                disabled={saveMutation.isPending}
              >
                Cancel
              </Button>
              <Button type="submit" disabled={saveMutation.isPending}>
                {saveMutation.isPending ? "Saving…" : "Save guest"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </div>
  );
}
