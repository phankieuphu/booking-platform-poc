"use client";

import React, { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, ArrowLeftRight, Plus } from "lucide-react";
import { api } from "@/lib/api/client";
import { isApiError } from "@/lib/api/problem";
import { queryKeys } from "@/lib/api/query-keys";
import { formatTimestamp } from "@/lib/format";
import type { StockMovementType } from "@/lib/api/types";
import { useSession } from "@/lib/auth/session-context";
import { PageHeader, DateInput } from "@/components/shared/page-header";
import { FormField } from "@/components/shared/form-field";
import { StatusBadge } from "@/components/shared/status-badge";
import {
  EmptyState,
  ErrorBanner,
  LoadingState,
  PendingMutationBanner,
  SuccessBanner,
} from "@/components/shared/state-views";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input, SelectInput } from "@/components/ui/input";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";

export default function HotelInventoryPage() {
  const { session, activeProperty, activePropertyId } = useSession();
  const tenantId = session?.tenantId ?? null;
  const queryClient = useQueryClient();

  const [lowStockOnly, setLowStockOnly] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);

  // Movement Dialog State
  const [movementOpen, setMovementOpen] = useState(false);
  const [movementType, setMovementType] = useState<StockMovementType>("consumption");
  const [materialId, setMaterialId] = useState("");
  const [quantity, setQuantity] = useState("1");
  const [fromLocationId, setFromLocationId] = useState("");
  const [toLocationId, setToLocationId] = useState("");
  const [departmentId, setDepartmentId] = useState("");
  const [roomId, setRoomId] = useState("");
  const [lotCode, setLotCode] = useState("");
  const [expiresOn, setExpiresOn] = useState("");
  const [reason, setReason] = useState("");

  // Create Material Form State
  const [matSku, setMatSku] = useState("");
  const [matName, setMatName] = useState("");
  const [matCat, setMatCat] = useState("Housekeeping Amenities");
  const [matUnit, setMatUnit] = useState("unit");
  const [matThreshold, setMatThreshold] = useState("10");
  const [matSupplierId, setMatSupplierId] = useState("");

  // Create Supplier Form State
  const [supName, setSupName] = useState("");
  const [supEmail, setSupEmail] = useState("");
  const [supPhone, setSupPhone] = useState("");
  const [supLead, setSupLead] = useState("3");

  const balancesQuery = useQuery({
    queryKey: activePropertyId
      ? queryKeys.property.stockBalances(tenantId, activePropertyId, {
          lowStockOnly,
        })
      : ["disabled"],
    queryFn: () =>
      api.listStockBalances(activePropertyId!, {
        lowStockOnly: lowStockOnly || undefined,
        limit: 100,
      }),
    enabled: Boolean(activePropertyId),
  });

  const movementsQuery = useQuery({
    queryKey: activePropertyId
      ? queryKeys.property.stockMovements(tenantId, activePropertyId, { limit: 50 })
      : ["disabled"],
    queryFn: () => api.listStockMovements(activePropertyId!, { limit: 50 }),
    enabled: Boolean(activePropertyId),
  });

  const alertsQuery = useQuery({
    queryKey: activePropertyId
      ? queryKeys.property.lowStockAlerts(tenantId, activePropertyId)
      : ["disabled"],
    queryFn: () => api.listLowStockAlerts(activePropertyId!),
    enabled: Boolean(activePropertyId),
  });

  const materialsQuery = useQuery({
    queryKey: activePropertyId
      ? queryKeys.property.materials(tenantId, activePropertyId, {})
      : ["disabled"],
    queryFn: () => api.listMaterials(activePropertyId!, { limit: 100 }),
    enabled: Boolean(activePropertyId),
  });

  const suppliersQuery = useQuery({
    queryKey: activePropertyId
      ? queryKeys.property.suppliers(tenantId, activePropertyId)
      : ["disabled"],
    queryFn: () => api.listSuppliers(activePropertyId!),
    enabled: Boolean(activePropertyId),
  });

  const locationsQuery = useQuery({
    queryKey: activePropertyId
      ? queryKeys.property.storageLocations(tenantId, activePropertyId)
      : ["disabled"],
    queryFn: () => api.listStorageLocations(activePropertyId!),
    enabled: Boolean(activePropertyId),
  });

  const departmentsQuery = useQuery({
    queryKey: activePropertyId
      ? queryKeys.property.departments(tenantId, activePropertyId)
      : ["disabled"],
    queryFn: () => api.listDepartments(activePropertyId!),
    enabled: Boolean(activePropertyId),
  });

  const roomsQuery = useQuery({
    queryKey: activePropertyId
      ? queryKeys.property.rooms(tenantId, activePropertyId)
      : ["disabled"],
    queryFn: () => api.listRooms(activePropertyId!),
    enabled: Boolean(activePropertyId) && movementOpen,
  });

  const invalidateInventory = () => {
    if (!activePropertyId) return;
    queryClient.invalidateQueries({
      queryKey: queryKeys.property.all(tenantId, activePropertyId),
    });
  };

  const movementMutation = useMutation({
    mutationFn: () => {
      const usesFrom =
        movementType === "consumption" ||
        movementType === "transfer" ||
        movementType === "adjustment";
      const usesTo = movementType === "receipt" || movementType === "transfer";
      const usesAttribution = movementType === "consumption";

      return api.createStockMovement(activePropertyId!, {
        movementType,
        materialId,
        quantity: Number(quantity),
        fromLocationId: usesFrom && fromLocationId ? fromLocationId : undefined,
        toLocationId: usesTo && toLocationId ? toLocationId : undefined,
        departmentId: usesAttribution && departmentId ? departmentId : undefined,
        roomId: usesAttribution && roomId ? roomId : undefined,
        lotCode: lotCode.trim() || undefined,
        expiresOn: expiresOn || undefined,
        reason: reason.trim(),
      });
    },
    onSuccess: (res) => {
      setMovementOpen(false);
      setReason("");
      setLotCode("");
      setNotice(
        `Stock movement committed (${res.movementIds.length} ${res.movementIds.length === 1 ? "entry" : "entries"}). Balances and low-stock alerts refreshed.`,
      );
      invalidateInventory();
    },
  });

  const createMaterialMutation = useMutation({
    mutationFn: () =>
      api.createMaterial(activePropertyId!, {
        sku: matSku.trim().toUpperCase(),
        name: matName.trim(),
        categoryName: matCat.trim(),
        baseUnit: matUnit.trim(),
        reorderThreshold: Number(matThreshold),
        supplierId: matSupplierId || undefined,
      }),
    onSuccess: () => {
      setMatSku("");
      setMatName("");
      setNotice("Material added to catalog.");
      invalidateInventory();
    },
  });

  const createSupplierMutation = useMutation({
    mutationFn: () =>
      api.createSupplier(activePropertyId!, {
        name: supName.trim(),
        contactEmail: supEmail.trim() || undefined,
        contactPhone: supPhone.trim() || undefined,
        leadTimeDays: supLead ? Number(supLead) : undefined,
      }),
    onSuccess: () => {
      setSupName("");
      setSupEmail("");
      setSupPhone("");
      setNotice("Supplier added.");
      invalidateInventory();
    },
  });

  if (!activePropertyId || !activeProperty) {
    return <EmptyState title="Select a property to manage stock and suppliers" />;
  }

  const alerts = alertsQuery.data?.items ?? [];
  const balances = balancesQuery.data?.items ?? [];
  const movements = movementsQuery.data?.items ?? [];
  const materials = materialsQuery.data?.items ?? [];
  const suppliers = suppliersQuery.data?.items ?? [];
  const locations = locationsQuery.data?.items ?? [];
  const departments = departmentsQuery.data?.items ?? [];
  const rooms = roomsQuery.data?.items ?? [];

  const moveFieldErrors = isApiError(movementMutation.error)
    ? movementMutation.error.fieldErrors
    : {};

  return (
    <div className="space-y-6">
      <PageHeader
        title="Materials, Stock & Suppliers"
        description={`Inventory ledger for ${activeProperty.name}. Stock balances are strictly nonnegative and movements are immutable.`}
        actions={
          <Button
            onClick={() => {
              movementMutation.reset();
              setMovementOpen(true);
            }}
          >
            <ArrowLeftRight className="h-4 w-4" aria-hidden="true" />
            Record Stock Movement
          </Button>
        }
      />

      {notice && <SuccessBanner message={notice} />}

      {alerts.length > 0 && (
        <div
          role="region"
          aria-label="Low stock alerts"
          className="rounded-lg border border-amber-300 bg-amber-50 p-4 text-amber-950"
        >
          <div className="flex items-center gap-2 font-semibold">
            <AlertTriangle className="h-4 w-4 text-amber-700" aria-hidden="true" />
            <span>
              {alerts.length} Low-Stock Alert{alerts.length === 1 ? "" : "s"}
            </span>
          </div>
          <ul className="mt-2 grid gap-1.5 text-xs sm:grid-cols-2 lg:grid-cols-3">
            {alerts.map((a) => (
              <li
                key={a.alertId}
                className="flex items-center justify-between rounded-md border border-amber-200 bg-white/80 px-2.5 py-1.5"
              >
                <span className="font-medium">
                  {a.materialName} ({a.sku})
                </span>
                <span className="font-semibold text-rose-700">
                  {a.currentQuantity} / {a.reorderThreshold} {a.baseUnit}
                </span>
              </li>
            ))}
          </ul>
        </div>
      )}

      <Tabs defaultValue="balances">
        <TabsList>
          <TabsTrigger value="balances">
            Stock Balances ({balances.length})
          </TabsTrigger>
          <TabsTrigger value="movements">
            Movement Ledger ({movements.length})
          </TabsTrigger>
          <TabsTrigger value="materials">
            Materials ({materials.length})
          </TabsTrigger>
          <TabsTrigger value="suppliers">
            Suppliers ({suppliers.length})
          </TabsTrigger>
        </TabsList>

        <TabsContent value="balances" className="space-y-4">
          <div className="flex items-center justify-between rounded-lg border border-border bg-card px-4 py-3">
            <label className="flex cursor-pointer items-center gap-2 text-sm font-medium">
              <input
                type="checkbox"
                checked={lowStockOnly}
                onChange={(e) => setLowStockOnly(e.target.checked)}
                className="h-4 w-4 accent-primary"
              />
              Show low-stock items only
            </label>
          </div>

          {balancesQuery.isLoading ? (
            <LoadingState label="Loading committed stock balances…" />
          ) : balancesQuery.error ? (
            <ErrorBanner
              error={balancesQuery.error}
              onRetry={() => balancesQuery.refetch()}
            />
          ) : balances.length === 0 ? (
            <EmptyState
              title="No stock balances found"
              description="Record a stock receipt to establish initial inventory balances."
            />
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Material / SKU</TableHead>
                  <TableHead>Location</TableHead>
                  <TableHead>Lot / Expiry</TableHead>
                  <TableHead className="text-right">On Hand</TableHead>
                  <TableHead className="text-right">Threshold</TableHead>
                  <TableHead>Alert State</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {balances.map((b) => (
                  <TableRow key={b.balanceId}>
                    <TableCell>
                      <div className="font-medium">{b.materialName}</div>
                      <div className="font-mono text-xs text-muted-foreground">
                        {b.sku}
                      </div>
                    </TableCell>
                    <TableCell>{b.locationName}</TableCell>
                    <TableCell className="text-xs text-muted-foreground">
                      {b.lotCode ? `Lot ${b.lotCode}` : "—"}
                      {b.expiresOn ? ` (exp ${b.expiresOn})` : ""}
                    </TableCell>
                    <TableCell className="text-right font-semibold">
                      {b.quantity} {b.baseUnit}
                    </TableCell>
                    <TableCell className="text-right text-xs text-muted-foreground">
                      {b.reorderThreshold} {b.baseUnit}
                    </TableCell>
                    <TableCell>
                      {b.isLowStock ? (
                        <Badge variant="danger">Low Stock</Badge>
                      ) : (
                        <Badge variant="success">Healthy</Badge>
                      )}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </TabsContent>

        <TabsContent value="movements" className="space-y-4">
          {movementsQuery.isLoading ? (
            <LoadingState label="Loading stock movements…" />
          ) : movementsQuery.error ? (
            <ErrorBanner error={movementsQuery.error} />
          ) : movements.length === 0 ? (
            <EmptyState title="No stock movements recorded yet" />
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Timestamp</TableHead>
                  <TableHead>Type</TableHead>
                  <TableHead>Material</TableHead>
                  <TableHead className="text-right">Qty Delta</TableHead>
                  <TableHead>Location / Attribution</TableHead>
                  <TableHead>Reason</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {movements.map((m) => (
                  <TableRow key={m.movementId}>
                    <TableCell className="whitespace-nowrap text-xs text-muted-foreground">
                      {formatTimestamp(m.occurredAt)}
                    </TableCell>
                    <TableCell>
                      <StatusBadge status={m.movementType} />
                    </TableCell>
                    <TableCell className="font-medium">{m.materialName}</TableCell>
                    <TableCell
                      className={`text-right font-mono font-semibold ${
                        m.quantityDelta < 0 ? "text-rose-700" : "text-emerald-700"
                      }`}
                    >
                      {m.quantityDelta > 0 ? `+${m.quantityDelta}` : m.quantityDelta}{" "}
                      {m.baseUnit}
                    </TableCell>
                    <TableCell className="text-xs text-muted-foreground">
                      <div>
                        {m.fromLocationName && `From: ${m.fromLocationName} `}
                        {m.toLocationName && `To: ${m.toLocationName}`}
                      </div>
                      {(m.departmentName || m.roomNumber) && (
                        <div>
                          {m.departmentName && `Dept: ${m.departmentName}`}
                          {m.roomNumber && ` · Room #${m.roomNumber}`}
                        </div>
                      )}
                    </TableCell>
                    <TableCell className="text-xs">
                      {m.reason ?? "—"}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </TabsContent>

        <TabsContent value="materials" className="space-y-6">
          <Card>
            <CardHeader>
              <CardTitle>Add Material</CardTitle>
            </CardHeader>
            <CardContent>
              <form
                className="grid gap-3 sm:grid-cols-2 lg:grid-cols-6"
                onSubmit={(e) => {
                  e.preventDefault();
                  createMaterialMutation.mutate();
                }}
              >
                {createMaterialMutation.error && (
                  <div className="sm:col-span-2 lg:col-span-6">
                    <ErrorBanner error={createMaterialMutation.error} />
                  </div>
                )}
                <FormField id="mat-sku" label="SKU" required>
                  <Input
                    id="mat-sku"
                    required
                    value={matSku}
                    onChange={(e) => setMatSku(e.target.value)}
                    placeholder="AMN-SOAP-50"
                  />
                </FormField>
                <FormField id="mat-name" label="Name" required>
                  <Input
                    id="mat-name"
                    required
                    value={matName}
                    onChange={(e) => setMatName(e.target.value)}
                    placeholder="Botanical Hand Soap"
                  />
                </FormField>
                <FormField id="mat-cat" label="Category" required>
                  <Input
                    id="mat-cat"
                    required
                    value={matCat}
                    onChange={(e) => setMatCat(e.target.value)}
                  />
                </FormField>
                <FormField id="mat-unit" label="Base unit" required>
                  <Input
                    id="mat-unit"
                    required
                    value={matUnit}
                    onChange={(e) => setMatUnit(e.target.value)}
                    placeholder="bottle / box / kg"
                  />
                </FormField>
                <FormField id="mat-thresh" label="Reorder threshold" required>
                  <Input
                    id="mat-thresh"
                    type="number"
                    min={0}
                    required
                    value={matThreshold}
                    onChange={(e) => setMatThreshold(e.target.value)}
                  />
                </FormField>
                <FormField id="mat-sup" label="Supplier">
                  <SelectInput
                    id="mat-sup"
                    value={matSupplierId}
                    onChange={(e) => setMatSupplierId(e.target.value)}
                  >
                    <option value="">Optional</option>
                    {suppliers.map((s) => (
                      <option key={s.supplierId} value={s.supplierId}>
                        {s.name}
                      </option>
                    ))}
                  </SelectInput>
                </FormField>
                <div className="sm:col-span-2 lg:col-span-6">
                  <Button type="submit" disabled={createMaterialMutation.isPending}>
                    <Plus className="h-4 w-4" aria-hidden="true" />
                    Add material
                  </Button>
                </div>
              </form>
            </CardContent>
          </Card>

          {materials.length === 0 ? (
            <EmptyState title="No materials in catalog" />
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>SKU</TableHead>
                  <TableHead>Name</TableHead>
                  <TableHead>Category</TableHead>
                  <TableHead>Base Unit</TableHead>
                  <TableHead>Reorder Threshold</TableHead>
                  <TableHead>Supplier</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {materials.map((m) => (
                  <TableRow key={m.materialId}>
                    <TableCell className="font-mono text-xs">{m.sku}</TableCell>
                    <TableCell className="font-medium">{m.name}</TableCell>
                    <TableCell>{m.categoryName}</TableCell>
                    <TableCell>{m.baseUnit}</TableCell>
                    <TableCell>{m.reorderThreshold}</TableCell>
                    <TableCell className="text-xs text-muted-foreground">
                      {m.supplierName ?? "—"}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </TabsContent>

        <TabsContent value="suppliers" className="space-y-6">
          <Card>
            <CardHeader>
              <CardTitle>Add Supplier</CardTitle>
            </CardHeader>
            <CardContent>
              <form
                className="grid gap-3 sm:grid-cols-2 lg:grid-cols-5"
                onSubmit={(e) => {
                  e.preventDefault();
                  createSupplierMutation.mutate();
                }}
              >
                {createSupplierMutation.error && (
                  <div className="sm:col-span-2 lg:col-span-5">
                    <ErrorBanner error={createSupplierMutation.error} />
                  </div>
                )}
                <FormField id="sup-name" label="Supplier name" required>
                  <Input
                    id="sup-name"
                    required
                    value={supName}
                    onChange={(e) => setSupName(e.target.value)}
                    placeholder="Pacific Linens Co."
                  />
                </FormField>
                <FormField id="sup-email" label="Contact email">
                  <Input
                    id="sup-email"
                    type="email"
                    value={supEmail}
                    onChange={(e) => setSupEmail(e.target.value)}
                  />
                </FormField>
                <FormField id="sup-phone" label="Phone">
                  <Input
                    id="sup-phone"
                    value={supPhone}
                    onChange={(e) => setSupPhone(e.target.value)}
                  />
                </FormField>
                <FormField id="sup-lead" label="Lead time (days)">
                  <Input
                    id="sup-lead"
                    type="number"
                    min={0}
                    value={supLead}
                    onChange={(e) => setSupLead(e.target.value)}
                  />
                </FormField>
                <div className="flex items-end">
                  <Button
                    type="submit"
                    className="w-full"
                    disabled={createSupplierMutation.isPending}
                  >
                    Add supplier
                  </Button>
                </div>
              </form>
            </CardContent>
          </Card>

          {suppliers.length === 0 ? (
            <EmptyState title="No suppliers configured" />
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Name</TableHead>
                  <TableHead>Email</TableHead>
                  <TableHead>Phone</TableHead>
                  <TableHead>Lead Time</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {suppliers.map((s) => (
                  <TableRow key={s.supplierId}>
                    <TableCell className="font-medium">{s.name}</TableCell>
                    <TableCell>{s.contactEmail ?? "—"}</TableCell>
                    <TableCell>{s.contactPhone ?? "—"}</TableCell>
                    <TableCell>
                      {s.leadTimeDays != null ? `${s.leadTimeDays} days` : "—"}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </TabsContent>
      </Tabs>

      {/* Record Stock Movement Dialog */}
      <Dialog open={movementOpen} onOpenChange={setMovementOpen}>
        <DialogContent className="max-h-[90vh] max-w-xl overflow-y-auto">
          <DialogHeader>
            <DialogTitle>Record Stock Movement</DialogTitle>
            <DialogDescription>
              Balances are locked server-side and cannot fall below zero. Pending until confirmed by the API.
            </DialogDescription>
          </DialogHeader>
          <form
            className="space-y-4"
            onSubmit={(e) => {
              e.preventDefault();
              movementMutation.mutate();
            }}
          >
            {movementMutation.isPending && (
              <PendingMutationBanner label="Posting stock movement and recalculating balances…" />
            )}
            {movementMutation.error && (
              <ErrorBanner
                error={movementMutation.error}
                onRetry={invalidateInventory}
              />
            )}

            <div className="grid gap-3 sm:grid-cols-2">
              <FormField id="mv-type" label="Movement type" required>
                <SelectInput
                  id="mv-type"
                  value={movementType}
                  onChange={(e) =>
                    setMovementType(e.target.value as StockMovementType)
                  }
                >
                  <option value="receipt">Receipt (Incoming stock)</option>
                  <option value="consumption">Consumption (Room / Dept use)</option>
                  <option value="transfer">Transfer (Between locations)</option>
                  <option value="adjustment">Adjustment</option>
                </SelectInput>
              </FormField>

              <FormField
                id="mv-qty"
                label="Quantity (base unit)"
                required
                error={moveFieldErrors.quantity}
              >
                <Input
                  id="mv-qty"
                  type="number"
                  step="any"
                  min={movementType === "adjustment" ? undefined : 0.01}
                  required
                  value={quantity}
                  onChange={(e) => setQuantity(e.target.value)}
                />
              </FormField>
            </div>

            <FormField
              id="mv-mat"
              label="Material"
              required
              error={moveFieldErrors.materialId}
            >
              <SelectInput
                id="mv-mat"
                required
                value={materialId}
                onChange={(e) => setMaterialId(e.target.value)}
              >
                <option value="">Select material…</option>
                {materials.map((m) => (
                  <option key={m.materialId} value={m.materialId}>
                    {m.name} ({m.sku} · {m.baseUnit})
                  </option>
                ))}
              </SelectInput>
            </FormField>

            <div className="grid gap-3 sm:grid-cols-2">
              {(movementType === "consumption" ||
                movementType === "transfer" ||
                movementType === "adjustment") && (
                <FormField
                  id="mv-from"
                  label="From storage location"
                  required={
                    movementType === "consumption" || movementType === "transfer"
                  }
                >
                  <SelectInput
                    id="mv-from"
                    required={
                      movementType === "consumption" ||
                      movementType === "transfer"
                    }
                    value={fromLocationId}
                    onChange={(e) => setFromLocationId(e.target.value)}
                  >
                    <option value="">Select location…</option>
                    {locations.map((loc) => (
                      <option key={loc.locationId} value={loc.locationId}>
                        {loc.name} ({loc.code})
                      </option>
                    ))}
                  </SelectInput>
                </FormField>
              )}

              {(movementType === "receipt" || movementType === "transfer") && (
                <FormField
                  id="mv-to"
                  label="To storage location"
                  required
                >
                  <SelectInput
                    id="mv-to"
                    required
                    value={toLocationId}
                    onChange={(e) => setToLocationId(e.target.value)}
                  >
                    <option value="">Select location…</option>
                    {locations.map((loc) => (
                      <option key={loc.locationId} value={loc.locationId}>
                        {loc.name} ({loc.code})
                      </option>
                    ))}
                  </SelectInput>
                </FormField>
              )}
            </div>

            {movementType === "consumption" && (
              <div className="grid gap-3 sm:grid-cols-2">
                <FormField id="mv-dept" label="Department attribution">
                  <SelectInput
                    id="mv-dept"
                    value={departmentId}
                    onChange={(e) => setDepartmentId(e.target.value)}
                  >
                    <option value="">Optional</option>
                    {departments.map((d) => (
                      <option key={d.departmentId} value={d.departmentId}>
                        {d.name}
                      </option>
                    ))}
                  </SelectInput>
                </FormField>
                <FormField id="mv-room" label="Room attribution">
                  <SelectInput
                    id="mv-room"
                    value={roomId}
                    onChange={(e) => setRoomId(e.target.value)}
                  >
                    <option value="">Optional</option>
                    {rooms.map((r) => (
                      <option key={r.roomId} value={r.roomId}>
                        Room #{r.roomNumber}
                      </option>
                    ))}
                  </SelectInput>
                </FormField>
              </div>
            )}

            <div className="grid gap-3 sm:grid-cols-2">
              <FormField id="mv-lot" label="Lot code (optional)">
                <Input
                  id="mv-lot"
                  value={lotCode}
                  onChange={(e) => setLotCode(e.target.value)}
                  placeholder="LOT-2026-Q4"
                />
              </FormField>
              <FormField id="mv-exp" label="Expiry date (optional)">
                <DateInput
                  id="mv-exp"
                  value={expiresOn}
                  onChange={(e) => setExpiresOn(e.target.value)}
                />
              </FormField>
            </div>

            <FormField
              id="mv-reason"
              label="Reason"
              required
              error={moveFieldErrors.reason}
            >
              <Input
                id="mv-reason"
                required
                value={reason}
                onChange={(e) => setReason(e.target.value)}
                placeholder="Housekeeping room replenishment / supplier delivery"
              />
            </FormField>

            <DialogFooter>
              <Button
                variant="outline"
                onClick={() => setMovementOpen(false)}
                disabled={movementMutation.isPending}
              >
                Cancel
              </Button>
              <Button type="submit" disabled={movementMutation.isPending}>
                {movementMutation.isPending ? "Committing…" : "Commit movement"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </div>
  );
}
