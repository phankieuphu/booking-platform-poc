"use client";

import React, { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { UserPlus } from "lucide-react";
import { api } from "@/lib/api/client";
import { isApiError } from "@/lib/api/problem";
import { queryKeys } from "@/lib/api/query-keys";
import type { StaffMember, UUID } from "@/lib/api/types";
import { useSession } from "@/lib/auth/session-context";
import { PageHeader } from "@/components/shared/page-header";
import { FormField } from "@/components/shared/form-field";
import { StatusBadge } from "@/components/shared/status-badge";
import {
  EmptyState,
  ErrorBanner,
  LoadingState,
  SuccessBanner,
} from "@/components/shared/state-views";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input, SelectInput } from "@/components/ui/input";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";

export default function HotelStaffPage() {
  const { session } = useSession();
  const tenantId = session?.tenantId ?? null;
  const queryClient = useQueryClient();

  const [search, setSearch] = useState("");
  const [dialogOpen, setDialogOpen] = useState(false);
  const [editingStaff, setEditingStaff] = useState<StaffMember | null>(null);

  const [fullName, setFullName] = useState("");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [status, setStatus] = useState<"active" | "disabled">("active");
  const [selectedRoleIds, setSelectedRoleIds] = useState<UUID[]>([]);
  const [selectedPropertyIds, setSelectedPropertyIds] = useState<UUID[]>([]);
  const [feedback, setFeedback] = useState<string | null>(null);

  const staffQuery = useQuery({
    queryKey: queryKeys.tenant.staff(tenantId, { q: search || undefined }),
    queryFn: () => api.listStaff({ q: search || undefined, limit: 50 }),
    enabled: Boolean(tenantId),
  });

  const rolesQuery = useQuery({
    queryKey: queryKeys.tenant.roles(tenantId),
    queryFn: () => api.listRoles(),
    enabled: Boolean(tenantId),
  });

  const propertiesQuery = useQuery({
    queryKey: queryKeys.tenant.properties(tenantId),
    queryFn: () => api.listProperties(),
    enabled: Boolean(tenantId),
  });

  const saveMutation = useMutation({
    mutationFn: async () => {
      if (editingStaff) {
        return api.updateStaff(editingStaff.staffId, {
          fullName: fullName.trim(),
          status,
          roleIds: selectedRoleIds,
          assignedPropertyIds: selectedPropertyIds,
        });
      }
      return api.createStaff({
        fullName: fullName.trim(),
        email: email.trim(),
        password: password || undefined,
        roleIds: selectedRoleIds,
        assignedPropertyIds: selectedPropertyIds,
      });
    },
    onSuccess: () => {
      queryClient.invalidateQueries({
        queryKey: queryKeys.tenant.all(tenantId),
      });
      setDialogOpen(false);
      setFeedback(
        editingStaff
          ? "Staff member roles and property assignments updated."
          : "Staff account created with scoped permissions.",
      );
    },
  });

  const openCreate = () => {
    setEditingStaff(null);
    setFullName("");
    setEmail("");
    setPassword("");
    setStatus("active");
    setSelectedRoleIds([]);
    setSelectedPropertyIds([]);
    saveMutation.reset();
    setDialogOpen(true);
  };

  const openEdit = (member: StaffMember) => {
    setEditingStaff(member);
    setFullName(member.fullName);
    setEmail(member.email);
    setPassword("");
    setStatus(member.status === "disabled" ? "disabled" : "active");
    setSelectedRoleIds(member.roleIds);
    setSelectedPropertyIds(member.assignedPropertyIds);
    saveMutation.reset();
    setDialogOpen(true);
  };

  const toggleItem = (list: UUID[], id: UUID, setter: (v: UUID[]) => void) => {
    setter(list.includes(id) ? list.filter((x) => x !== id) : [...list, id]);
  };

  const roles = rolesQuery.data?.items ?? [];
  const properties = propertiesQuery.data?.items ?? [];
  const staff = staffQuery.data?.items ?? [];
  const fieldErrors = isApiError(saveMutation.error)
    ? saveMutation.error.fieldErrors
    : {};

  return (
    <div className="space-y-6">
      <PageHeader
        title="Staff & Permissions"
        description="Assign staff roles and restrict property access. Permissions are enforced server-side independently of role names."
        actions={
          <Button onClick={openCreate}>
            <UserPlus className="h-4 w-4" aria-hidden="true" />
            Add Staff Member
          </Button>
        }
      />

      {feedback && <SuccessBanner message={feedback} />}

      <div className="flex flex-col gap-3 rounded-lg border border-border bg-card p-4 sm:flex-row sm:items-center">
        <div className="flex-1">
          <label htmlFor="staff-search" className="sr-only">
            Search staff by name or email
          </label>
          <Input
            id="staff-search"
            placeholder="Filter staff by name or email…"
            value={search}
            onChange={(e) => setSearch(e.target.value)}
          />
        </div>
      </div>

      {staffQuery.isLoading ? (
        <LoadingState label="Loading staff directory…" />
      ) : staffQuery.error ? (
        <ErrorBanner
          error={staffQuery.error}
          onRetry={() => staffQuery.refetch()}
        />
      ) : staff.length === 0 ? (
        <EmptyState
          title="No staff members found"
          description="Add managers, receptionists, housekeeping, or accountants and scope them to specific properties."
          action={<Button onClick={openCreate}>Add first staff member</Button>}
        />
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Staff Member</TableHead>
              <TableHead>Status</TableHead>
              <TableHead>Roles</TableHead>
              <TableHead>Assigned Properties</TableHead>
              <TableHead className="text-right">Action</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {staff.map((m) => (
              <TableRow key={m.staffId}>
                <TableCell>
                  <div className="font-medium">{m.fullName}</div>
                  <div className="text-xs text-muted-foreground">{m.email}</div>
                </TableCell>
                <TableCell>
                  <StatusBadge status={m.status} />
                </TableCell>
                <TableCell>
                  <div className="flex flex-wrap gap-1">
                    {m.roleNames.map((role) => (
                      <Badge key={role} variant="secondary">
                        {role}
                      </Badge>
                    ))}
                  </div>
                </TableCell>
                <TableCell className="text-xs text-muted-foreground">
                  {m.assignedPropertyIds.length === 0
                    ? "None"
                    : m.assignedPropertyIds
                        .map(
                          (pid) =>
                            properties.find((p) => p.propertyId === pid)?.name ??
                            pid.slice(0, 8),
                        )
                        .join(", ")}
                </TableCell>
                <TableCell className="text-right">
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={() => openEdit(m)}
                  >
                    Manage Access
                  </Button>
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}

      <Dialog open={dialogOpen} onOpenChange={setDialogOpen}>
        <DialogContent className="max-w-xl">
          <DialogHeader>
            <DialogTitle>
              {editingStaff ? "Edit Staff Access" : "Add Staff Member"}
            </DialogTitle>
            <DialogDescription>
              Choose roles and the exact properties this person is authorized to operate.
            </DialogDescription>
          </DialogHeader>

          <form
            className="space-y-4"
            onSubmit={(e) => {
              e.preventDefault();
              saveMutation.mutate();
            }}
          >
            {saveMutation.error && <ErrorBanner error={saveMutation.error} />}

            <div className="grid gap-4 sm:grid-cols-2">
              <FormField
                id="staff-name"
                label="Full name"
                required
                error={fieldErrors.fullName}
              >
                <Input
                  id="staff-name"
                  required
                  value={fullName}
                  onChange={(e) => setFullName(e.target.value)}
                />
              </FormField>

              <FormField
                id="staff-email"
                label="Work email"
                required={!editingStaff}
                error={fieldErrors.email}
              >
                <Input
                  id="staff-email"
                  type="email"
                  required={!editingStaff}
                  disabled={Boolean(editingStaff)}
                  value={email}
                  onChange={(e) => setEmail(e.target.value)}
                />
              </FormField>
            </div>

            {!editingStaff ? (
              <FormField
                id="staff-password"
                label="Initial password"
                required
                error={fieldErrors.password}
              >
                <Input
                  id="staff-password"
                  type="password"
                  minLength={8}
                  required
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                />
              </FormField>
            ) : (
              <FormField id="staff-status" label="Account status">
                <SelectInput
                  id="staff-status"
                  value={status}
                  onChange={(e) =>
                    setStatus(e.target.value as "active" | "disabled")
                  }
                >
                  <option value="active">Active</option>
                  <option value="disabled">Disabled</option>
                </SelectInput>
              </FormField>
            )}

            <fieldset className="space-y-2 rounded-md border border-border p-3">
              <legend className="px-1 text-xs font-semibold uppercase tracking-wider text-muted-foreground">
                Roles &amp; Permissions
              </legend>
              <div className="grid gap-2 sm:grid-cols-2">
                {roles.map((role) => (
                  <label
                    key={role.roleId}
                    className="flex cursor-pointer items-start gap-2 rounded-md border border-border/60 p-2 text-sm hover:bg-secondary/50"
                  >
                    <input
                      type="checkbox"
                      checked={selectedRoleIds.includes(role.roleId)}
                      onChange={() =>
                        toggleItem(
                          selectedRoleIds,
                          role.roleId,
                          setSelectedRoleIds,
                        )
                      }
                      className="mt-0.5 h-4 w-4 accent-primary"
                    />
                    <div>
                      <div className="font-medium">{role.name}</div>
                      <div className="text-xs text-muted-foreground">
                        {role.description}
                      </div>
                    </div>
                  </label>
                ))}
              </div>
            </fieldset>

            <fieldset className="space-y-2 rounded-md border border-border p-3">
              <legend className="px-1 text-xs font-semibold uppercase tracking-wider text-muted-foreground">
                Assigned Properties
              </legend>
              {properties.length === 0 ? (
                <p className="text-xs text-muted-foreground">
                  No properties created yet.
                </p>
              ) : (
                <div className="grid gap-2 sm:grid-cols-2">
                  {properties.map((prop) => (
                    <label
                      key={prop.propertyId}
                      className="flex cursor-pointer items-center gap-2 rounded-md border border-border/60 p-2 text-sm hover:bg-secondary/50"
                    >
                      <input
                        type="checkbox"
                        checked={selectedPropertyIds.includes(prop.propertyId)}
                        onChange={() =>
                          toggleItem(
                            selectedPropertyIds,
                            prop.propertyId,
                            setSelectedPropertyIds,
                          )
                        }
                        className="h-4 w-4 accent-primary"
                      />
                      <span className="truncate font-medium">{prop.name}</span>
                    </label>
                  ))}
                </div>
              )}
            </fieldset>

            <DialogFooter>
              <Button
                variant="outline"
                onClick={() => setDialogOpen(false)}
                disabled={saveMutation.isPending}
              >
                Cancel
              </Button>
              <Button type="submit" disabled={saveMutation.isPending}>
                {saveMutation.isPending ? "Saving…" : "Save access"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </div>
  );
}
