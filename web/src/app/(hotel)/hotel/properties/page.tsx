"use client";

import React, { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Plus, Wrench } from "lucide-react";
import { api } from "@/lib/api/client";
import { isApiError } from "@/lib/api/problem";
import { queryKeys } from "@/lib/api/query-keys";
import { formatMoney, parseMajorToMinor } from "@/lib/format";
import type { Room, RoomOperationalStatus } from "@/lib/api/types";
import { useSession } from "@/lib/auth/session-context";
import { PageHeader, DateInput } from "@/components/shared/page-header";
import { FormField } from "@/components/shared/form-field";
import { StatusBadge } from "@/components/shared/status-badge";
import {
  EmptyState,
  ErrorBanner,
  LoadingState,
  SuccessBanner,
} from "@/components/shared/state-views";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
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
import { OperatingPoliciesSection } from "@/components/hotel/operating-policies-section";
import { hasPermission, PERMISSIONS } from "@/lib/api/permissions";

export default function HotelPropertiesPage() {
  const { session, activeProperty, activePropertyId, refreshSession } = useSession();
  const tenantId = session?.tenantId ?? null;
  const queryClient = useQueryClient();

  const [notice, setNotice] = useState<string | null>(null);

  // Create property form
  const [propName, setPropName] = useState("");
  const [propSlug, setPropSlug] = useState("");
  const [propCurrency, setPropCurrency] = useState("USD");
  const [propTz, setPropTz] = useState("America/New_York");
  const [propPublished, setPropPublished] = useState(true);

  // Building / Floor forms
  const [bldgName, setBldgName] = useState("");
  const [bldgCode, setBldgCode] = useState("");
  const [floorBuildingId, setFloorBuildingId] = useState("");
  const [floorName, setFloorName] = useState("");
  const [floorLevel, setFloorLevel] = useState("1");

  // Room Type form
  const [rtName, setRtName] = useState("");
  const [rtCode, setRtCode] = useState("");
  const [rtMaxOcc, setRtMaxOcc] = useState("2");
  const [rtBaseRate, setRtBaseRate] = useState("180.00");
  const [rtAmenities, setRtAmenities] = useState("Wi-Fi, Air Conditioning, Desk");

  // Physical Room form
  const [roomNumber, setRoomNumber] = useState("");
  const [roomTypeId, setRoomTypeId] = useState("");
  const [roomBuildingId, setRoomBuildingId] = useState("");
  const [roomFloorId, setRoomFloorId] = useState("");

  // Rate Plan & Seasonal Rule forms
  const [rpName, setRpName] = useState("");
  const [rpCode, setRpCode] = useState("");
  const [rpRoomTypeId, setRpRoomTypeId] = useState("");
  const [rpNightlyRate, setRpNightlyRate] = useState("195.00");
  const [rpRefundable, setRpRefundable] = useState(true);

  const [srName, setSrName] = useState("");
  const [srRoomTypeId, setSrRoomTypeId] = useState("");
  const [srStartDate, setSrStartDate] = useState("");
  const [srEndDate, setSrEndDate] = useState("");
  const [srAdjType, setSrAdjType] = useState<"percentage" | "fixed_minor">("percentage");
  const [srAdjVal, setSrAdjVal] = useState("15");

  // Operational Room Status Modal
  const [statusRoom, setStatusRoom] = useState<Room | null>(null);
  const [newRoomStatus, setNewRoomStatus] = useState<RoomOperationalStatus>("available");
  const [statusStartDate, setStatusStartDate] = useState("");
  const [statusEndDate, setStatusEndDate] = useState("");
  const [statusReason, setStatusReason] = useState("");

  const propertiesQuery = useQuery({
    queryKey: queryKeys.tenant.properties(tenantId),
    queryFn: () => api.listProperties(),
    enabled: Boolean(tenantId),
  });

  const buildingsQuery = useQuery({
    queryKey: activePropertyId
      ? queryKeys.property.buildings(tenantId, activePropertyId)
      : ["disabled"],
    queryFn: () => api.listBuildings(activePropertyId!),
    enabled: Boolean(activePropertyId),
  });

  const floorsQuery = useQuery({
    queryKey: activePropertyId
      ? queryKeys.property.floors(tenantId, activePropertyId)
      : ["disabled"],
    queryFn: () => api.listFloors(activePropertyId!),
    enabled: Boolean(activePropertyId),
  });

  const roomTypesQuery = useQuery({
    queryKey: activePropertyId
      ? queryKeys.property.roomTypes(tenantId, activePropertyId)
      : ["disabled"],
    queryFn: () => api.listRoomTypes(activePropertyId!),
    enabled: Boolean(activePropertyId),
  });

  const roomsQuery = useQuery({
    queryKey: activePropertyId
      ? queryKeys.property.rooms(tenantId, activePropertyId)
      : ["disabled"],
    queryFn: () => api.listRooms(activePropertyId!),
    enabled: Boolean(activePropertyId),
  });

  const ratePlansQuery = useQuery({
    queryKey: activePropertyId
      ? queryKeys.property.ratePlans(tenantId, activePropertyId)
      : ["disabled"],
    queryFn: () => api.listRatePlans(activePropertyId!),
    enabled: Boolean(activePropertyId),
  });

  const seasonalRulesQuery = useQuery({
    queryKey: activePropertyId
      ? queryKeys.property.seasonalRules(tenantId, activePropertyId)
      : ["disabled"],
    queryFn: () => api.listSeasonalRules(activePropertyId!),
    enabled: Boolean(activePropertyId),
  });

  const createPropertyMutation = useMutation({
    mutationFn: () =>
      api.createProperty({
        name: propName.trim(),
        slug: propSlug.trim().toLowerCase(),
        currency: propCurrency,
        timeZone: propTz,
        published: propPublished,
      }),
    onSuccess: async () => {
      setPropName("");
      setPropSlug("");
      setNotice("Property created.");
      await queryClient.invalidateQueries({
        queryKey: queryKeys.tenant.properties(tenantId),
      });
      await refreshSession();
    },
  });

  const createBuildingMutation = useMutation({
    mutationFn: () =>
      api.createBuilding(activePropertyId!, {
        name: bldgName.trim(),
        code: bldgCode.trim().toUpperCase(),
      }),
    onSuccess: () => {
      setBldgName("");
      setBldgCode("");
      setNotice("Building added.");
      queryClient.invalidateQueries({
        queryKey: queryKeys.property.buildings(tenantId, activePropertyId!),
      });
    },
  });

  const createFloorMutation = useMutation({
    mutationFn: () =>
      api.createFloor(activePropertyId!, {
        buildingId: floorBuildingId,
        name: floorName.trim(),
        levelNumber: Number(floorLevel),
      }),
    onSuccess: () => {
      setFloorName("");
      setNotice("Floor added.");
      queryClient.invalidateQueries({
        queryKey: queryKeys.property.floors(tenantId, activePropertyId!),
      });
    },
  });

  const createRoomTypeMutation = useMutation({
    mutationFn: () => {
      const currency = activeProperty?.currency ?? "USD";
      const minor = parseMajorToMinor(rtBaseRate, currency) ?? 0;
      return api.createRoomType(activePropertyId!, {
        name: rtName.trim(),
        code: rtCode.trim().toUpperCase(),
        maxOccupancy: Number(rtMaxOcc),
        baseRateMinor: minor,
        currency,
        amenities: rtAmenities
          .split(",")
          .map((s) => s.trim())
          .filter(Boolean),
      });
    },
    onSuccess: () => {
      setRtName("");
      setRtCode("");
      setNotice("Room type created.");
      queryClient.invalidateQueries({
        queryKey: queryKeys.property.roomTypes(tenantId, activePropertyId!),
      });
    },
  });

  const createRoomMutation = useMutation({
    mutationFn: () =>
      api.createRoom(activePropertyId!, {
        roomNumber: roomNumber.trim(),
        roomTypeId,
        buildingId: roomBuildingId || undefined,
        floorId: roomFloorId || undefined,
      }),
    onSuccess: () => {
      setRoomNumber("");
      setNotice("Physical room added.");
      queryClient.invalidateQueries({
        queryKey: queryKeys.property.all(tenantId, activePropertyId!),
      });
    },
  });

  const updateRoomStatusMutation = useMutation({
    mutationFn: () =>
      api.updateRoomStatus(activePropertyId!, statusRoom!.roomId, {
        status: newRoomStatus,
        startDate: statusStartDate || undefined,
        endDate: statusEndDate || undefined,
        reason: statusReason.trim() || undefined,
      }),
    onSuccess: () => {
      setStatusRoom(null);
      setStatusReason("");
      setNotice("Room operational status updated.");
      queryClient.invalidateQueries({
        queryKey: queryKeys.property.all(tenantId, activePropertyId!),
      });
    },
  });

  const createRatePlanMutation = useMutation({
    mutationFn: () => {
      const currency = activeProperty?.currency ?? "USD";
      const minor = parseMajorToMinor(rpNightlyRate, currency) ?? 0;
      return api.createRatePlan(activePropertyId!, {
        roomTypeId: rpRoomTypeId,
        name: rpName.trim(),
        code: rpCode.trim().toUpperCase(),
        nightlyRateMinor: minor,
        currency,
        refundable: rpRefundable,
      });
    },
    onSuccess: () => {
      setRpName("");
      setRpCode("");
      setNotice("Rate plan created.");
      queryClient.invalidateQueries({
        queryKey: queryKeys.property.ratePlans(tenantId, activePropertyId!),
      });
    },
  });

  const createSeasonalRuleMutation = useMutation({
    mutationFn: () =>
      api.createSeasonalRule(activePropertyId!, {
        name: srName.trim(),
        roomTypeId: srRoomTypeId || undefined,
        startDate: srStartDate,
        endDate: srEndDate,
        adjustmentType: srAdjType,
        adjustmentValue: Number(srAdjVal),
      }),
    onSuccess: () => {
      setSrName("");
      setNotice("Seasonal pricing rule created.");
      queryClient.invalidateQueries({
        queryKey: queryKeys.property.seasonalRules(tenantId, activePropertyId!),
      });
    },
  });

  const properties = propertiesQuery.data?.items ?? [];
  const buildings = buildingsQuery.data?.items ?? [];
  const floors = floorsQuery.data?.items ?? [];
  const roomTypes = roomTypesQuery.data?.items ?? [];
  const rooms = roomsQuery.data?.items ?? [];
  const ratePlans = ratePlansQuery.data?.items ?? [];
  const seasonalRules = seasonalRulesQuery.data?.items ?? [];
  const canReadPolicies = hasPermission(session, PERMISSIONS.POLICIES_READ);

  return (
    <div className="space-y-6">
      <PageHeader
        title="Properties, Rooms & Rates"
        description={
          activeProperty
            ? `Active property: ${activeProperty.name} (${activeProperty.currency} · ${activeProperty.timeZone})`
            : "Configure properties, physical room layout, housekeeping status, and rate rules."
        }
      />

      {notice && <SuccessBanner message={notice} />}

      <Tabs defaultValue="properties">
        <TabsList>
          <TabsTrigger value="properties">Properties ({properties.length})</TabsTrigger>
          <TabsTrigger value="structure" disabled={!activePropertyId}>
            Buildings &amp; Floors
          </TabsTrigger>
          <TabsTrigger value="room-types" disabled={!activePropertyId}>
            Room Types ({roomTypes.length})
          </TabsTrigger>
          <TabsTrigger value="rooms" disabled={!activePropertyId}>
            Physical Rooms ({rooms.length})
          </TabsTrigger>
          <TabsTrigger value="rates" disabled={!activePropertyId}>
            Rates &amp; Seasonal Rules
          </TabsTrigger>
          {canReadPolicies && (
            <TabsTrigger value="policies" disabled={!activePropertyId}>
              Operating Policies
            </TabsTrigger>
          )}
        </TabsList>

        {/* Properties Tab */}
        <TabsContent value="properties" className="space-y-6">
          <Card>
            <CardHeader>
              <CardTitle>Add Property</CardTitle>
              <CardDescription>
                Each property uses one currency and one IANA time zone for business dates and sequential invoices.
              </CardDescription>
            </CardHeader>
            <CardContent>
              <form
                className="grid gap-4 sm:grid-cols-2 lg:grid-cols-5"
                onSubmit={(e) => {
                  e.preventDefault();
                  createPropertyMutation.mutate();
                }}
              >
                {createPropertyMutation.error && (
                  <div className="sm:col-span-2 lg:col-span-5">
                    <ErrorBanner error={createPropertyMutation.error} />
                  </div>
                )}
                <FormField id="prop-name" label="Property name" required>
                  <Input
                    id="prop-name"
                    required
                    value={propName}
                    onChange={(e) => setPropName(e.target.value)}
                    placeholder="Grand Harbor Hotel"
                  />
                </FormField>
                <FormField id="prop-slug" label="Public URL slug" required>
                  <Input
                    id="prop-slug"
                    required
                    value={propSlug}
                    onChange={(e) => setPropSlug(e.target.value)}
                    placeholder="grand-harbor"
                  />
                </FormField>
                <FormField id="prop-currency" label="Currency" required>
                  <SelectInput
                    id="prop-currency"
                    value={propCurrency}
                    onChange={(e) => setPropCurrency(e.target.value)}
                  >
                    <option value="USD">USD</option>
                    <option value="EUR">EUR</option>
                    <option value="GBP">GBP</option>
                    <option value="JPY">JPY</option>
                    <option value="VND">VND</option>
                    <option value="SGD">SGD</option>
                  </SelectInput>
                </FormField>
                <FormField id="prop-tz" label="Time zone" required>
                  <SelectInput
                    id="prop-tz"
                    value={propTz}
                    onChange={(e) => setPropTz(e.target.value)}
                  >
                    <option value="America/New_York">America/New_York</option>
                    <option value="America/Los_Angeles">America/Los_Angeles</option>
                    <option value="Europe/London">Europe/London</option>
                    <option value="Asia/Singapore">Asia/Singapore</option>
                    <option value="Asia/Ho_Chi_Minh">Asia/Ho_Chi_Minh</option>
                    <option value="Asia/Tokyo">Asia/Tokyo</option>
                    <option value="UTC">UTC</option>
                  </SelectInput>
                </FormField>
                <div className="flex flex-col justify-end gap-2">
                  <label className="flex items-center gap-2 text-xs font-medium">
                    <input
                      type="checkbox"
                      checked={propPublished}
                      onChange={(e) => setPropPublished(e.target.checked)}
                      className="h-4 w-4 accent-primary"
                    />
                    Publish booking page
                  </label>
                  <Button type="submit" disabled={createPropertyMutation.isPending}>
                    <Plus className="h-4 w-4" aria-hidden="true" />
                    {createPropertyMutation.isPending ? "Creating…" : "Add property"}
                  </Button>
                </div>
              </form>
            </CardContent>
          </Card>

          {propertiesQuery.isLoading ? (
            <LoadingState label="Loading properties…" />
          ) : propertiesQuery.error ? (
            <ErrorBanner error={propertiesQuery.error} />
          ) : properties.length === 0 ? (
            <EmptyState title="No properties yet" />
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Name</TableHead>
                  <TableHead>Slug</TableHead>
                  <TableHead>Currency</TableHead>
                  <TableHead>Time Zone</TableHead>
                  <TableHead>Status</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {properties.map((p) => (
                  <TableRow key={p.propertyId}>
                    <TableCell className="font-medium">{p.name}</TableCell>
                    <TableCell className="font-mono text-xs">{p.slug}</TableCell>
                    <TableCell>{p.currency}</TableCell>
                    <TableCell>{p.timeZone}</TableCell>
                    <TableCell>
                      <StatusBadge status={p.published ? "active" : "disabled"} />
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </TabsContent>

        {/* Buildings & Floors Tab */}
        <TabsContent value="structure" className="grid gap-6 lg:grid-cols-2">
          <Card>
            <CardHeader>
              <CardTitle>Buildings</CardTitle>
            </CardHeader>
            <CardContent className="space-y-4">
              <form
                className="flex flex-wrap items-end gap-3"
                onSubmit={(e) => {
                  e.preventDefault();
                  createBuildingMutation.mutate();
                }}
              >
                <FormField id="bldg-name" label="Building name" required className="flex-1">
                  <Input
                    id="bldg-name"
                    required
                    value={bldgName}
                    onChange={(e) => setBldgName(e.target.value)}
                    placeholder="North Tower"
                  />
                </FormField>
                <FormField id="bldg-code" label="Code" required className="w-28">
                  <Input
                    id="bldg-code"
                    required
                    value={bldgCode}
                    onChange={(e) => setBldgCode(e.target.value)}
                    placeholder="NT"
                  />
                </FormField>
                <Button type="submit" disabled={createBuildingMutation.isPending}>
                  Add
                </Button>
              </form>
              {createBuildingMutation.error && (
                <ErrorBanner error={createBuildingMutation.error} />
              )}
              {buildings.length === 0 ? (
                <EmptyState title="No buildings defined" />
              ) : (
                <ul className="divide-y divide-border rounded-md border border-border">
                  {buildings.map((b) => (
                    <li
                      key={b.buildingId}
                      className="flex items-center justify-between px-3 py-2 text-sm"
                    >
                      <span className="font-medium">{b.name}</span>
                      <span className="font-mono text-xs text-muted-foreground">
                        {b.code}
                      </span>
                    </li>
                  ))}
                </ul>
              )}
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardTitle>Floors</CardTitle>
            </CardHeader>
            <CardContent className="space-y-4">
              <form
                className="grid gap-3 sm:grid-cols-3"
                onSubmit={(e) => {
                  e.preventDefault();
                  createFloorMutation.mutate();
                }}
              >
                <FormField id="floor-bldg" label="Building" required>
                  <SelectInput
                    id="floor-bldg"
                    required
                    value={floorBuildingId}
                    onChange={(e) => setFloorBuildingId(e.target.value)}
                  >
                    <option value="">Select…</option>
                    {buildings.map((b) => (
                      <option key={b.buildingId} value={b.buildingId}>
                        {b.name}
                      </option>
                    ))}
                  </SelectInput>
                </FormField>
                <FormField id="floor-name" label="Floor name" required>
                  <Input
                    id="floor-name"
                    required
                    value={floorName}
                    onChange={(e) => setFloorName(e.target.value)}
                    placeholder="Level 2"
                  />
                </FormField>
                <div className="flex items-end gap-2">
                  <FormField id="floor-level" label="Level" required className="flex-1">
                    <Input
                      id="floor-level"
                      type="number"
                      required
                      value={floorLevel}
                      onChange={(e) => setFloorLevel(e.target.value)}
                    />
                  </FormField>
                  <Button type="submit" disabled={createFloorMutation.isPending}>
                    Add
                  </Button>
                </div>
              </form>
              {createFloorMutation.error && (
                <ErrorBanner error={createFloorMutation.error} />
              )}
              {floors.length === 0 ? (
                <EmptyState title="No floors defined" />
              ) : (
                <ul className="divide-y divide-border rounded-md border border-border">
                  {floors.map((f) => (
                    <li
                      key={f.floorId}
                      className="flex items-center justify-between px-3 py-2 text-sm"
                    >
                      <span className="font-medium">{f.name}</span>
                      <span className="text-xs text-muted-foreground">
                        Level {f.levelNumber}
                      </span>
                    </li>
                  ))}
                </ul>
              )}
            </CardContent>
          </Card>
        </TabsContent>

        {/* Room Types Tab */}
        <TabsContent value="room-types" className="space-y-6">
          <Card>
            <CardHeader>
              <CardTitle>Create Room Type</CardTitle>
              <CardDescription>
                Guests book by room type; physical rooms are assigned provisionally at hold time.
              </CardDescription>
            </CardHeader>
            <CardContent>
              <form
                className="grid gap-4 sm:grid-cols-2 lg:grid-cols-5"
                onSubmit={(e) => {
                  e.preventDefault();
                  createRoomTypeMutation.mutate();
                }}
              >
                {createRoomTypeMutation.error && (
                  <div className="sm:col-span-2 lg:col-span-5">
                    <ErrorBanner error={createRoomTypeMutation.error} />
                  </div>
                )}
                <FormField id="rt-name" label="Room type name" required>
                  <Input
                    id="rt-name"
                    required
                    value={rtName}
                    onChange={(e) => setRtName(e.target.value)}
                    placeholder="Deluxe King"
                  />
                </FormField>
                <FormField id="rt-code" label="Code" required>
                  <Input
                    id="rt-code"
                    required
                    value={rtCode}
                    onChange={(e) => setRtCode(e.target.value)}
                    placeholder="DLX-K"
                  />
                </FormField>
                <FormField id="rt-occ" label="Max occupancy" required>
                  <Input
                    id="rt-occ"
                    type="number"
                    min={1}
                    max={20}
                    required
                    value={rtMaxOcc}
                    onChange={(e) => setRtMaxOcc(e.target.value)}
                  />
                </FormField>
                <FormField
                  id="rt-rate"
                  label={`Base rate (${activeProperty?.currency ?? "USD"})`}
                  required
                >
                  <Input
                    id="rt-rate"
                    required
                    value={rtBaseRate}
                    onChange={(e) => setRtBaseRate(e.target.value)}
                  />
                </FormField>
                <FormField id="rt-amenities" label="Amenities (comma-separated)">
                  <Input
                    id="rt-amenities"
                    value={rtAmenities}
                    onChange={(e) => setRtAmenities(e.target.value)}
                  />
                </FormField>
                <div className="sm:col-span-2 lg:col-span-5">
                  <Button type="submit" disabled={createRoomTypeMutation.isPending}>
                    {createRoomTypeMutation.isPending
                      ? "Creating…"
                      : "Create room type"}
                  </Button>
                </div>
              </form>
            </CardContent>
          </Card>

          {roomTypes.length === 0 ? (
            <EmptyState title="No room types yet" />
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Name</TableHead>
                  <TableHead>Code</TableHead>
                  <TableHead>Max Guests</TableHead>
                  <TableHead>Base Rate</TableHead>
                  <TableHead>Amenities</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {roomTypes.map((rt) => (
                  <TableRow key={rt.roomTypeId}>
                    <TableCell className="font-medium">{rt.name}</TableCell>
                    <TableCell className="font-mono text-xs">{rt.code}</TableCell>
                    <TableCell>{rt.maxOccupancy}</TableCell>
                    <TableCell>{formatMoney(rt.baseRate)}</TableCell>
                    <TableCell className="text-xs text-muted-foreground">
                      {rt.amenities.join(", ") || "—"}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </TabsContent>

        {/* Physical Rooms Tab */}
        <TabsContent value="rooms" className="space-y-6">
          <Card>
            <CardHeader>
              <CardTitle>Add Physical Room</CardTitle>
            </CardHeader>
            <CardContent>
              <form
                className="grid gap-4 sm:grid-cols-2 lg:grid-cols-5"
                onSubmit={(e) => {
                  e.preventDefault();
                  createRoomMutation.mutate();
                }}
              >
                {createRoomMutation.error && (
                  <div className="sm:col-span-2 lg:col-span-5">
                    <ErrorBanner error={createRoomMutation.error} />
                  </div>
                )}
                <FormField id="room-num" label="Room number" required>
                  <Input
                    id="room-num"
                    required
                    value={roomNumber}
                    onChange={(e) => setRoomNumber(e.target.value)}
                    placeholder="204"
                  />
                </FormField>
                <FormField id="room-type" label="Room type" required>
                  <SelectInput
                    id="room-type"
                    required
                    value={roomTypeId}
                    onChange={(e) => setRoomTypeId(e.target.value)}
                  >
                    <option value="">Select…</option>
                    {roomTypes.map((rt) => (
                      <option key={rt.roomTypeId} value={rt.roomTypeId}>
                        {rt.name}
                      </option>
                    ))}
                  </SelectInput>
                </FormField>
                <FormField id="room-bldg" label="Building">
                  <SelectInput
                    id="room-bldg"
                    value={roomBuildingId}
                    onChange={(e) => setRoomBuildingId(e.target.value)}
                  >
                    <option value="">Optional</option>
                    {buildings.map((b) => (
                      <option key={b.buildingId} value={b.buildingId}>
                        {b.name}
                      </option>
                    ))}
                  </SelectInput>
                </FormField>
                <FormField id="room-floor" label="Floor">
                  <SelectInput
                    id="room-floor"
                    value={roomFloorId}
                    onChange={(e) => setRoomFloorId(e.target.value)}
                  >
                    <option value="">Optional</option>
                    {floors.map((f) => (
                      <option key={f.floorId} value={f.floorId}>
                        {f.name}
                      </option>
                    ))}
                  </SelectInput>
                </FormField>
                <div className="flex items-end">
                  <Button
                    type="submit"
                    className="w-full"
                    disabled={createRoomMutation.isPending}
                  >
                    Add room
                  </Button>
                </div>
              </form>
            </CardContent>
          </Card>

          {rooms.length === 0 ? (
            <EmptyState title="No physical rooms configured" />
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Room #</TableHead>
                  <TableHead>Room Type</TableHead>
                  <TableHead>Operational Status</TableHead>
                  <TableHead>Notes</TableHead>
                  <TableHead className="text-right">Housekeeping / Maintenance</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {rooms.map((r) => (
                  <TableRow key={r.roomId}>
                    <TableCell className="font-semibold">#{r.roomNumber}</TableCell>
                    <TableCell>
                      {r.roomTypeName ??
                        roomTypes.find((rt) => rt.roomTypeId === r.roomTypeId)?.name ??
                        "—"}
                    </TableCell>
                    <TableCell>
                      <StatusBadge status={r.operationalStatus} />
                    </TableCell>
                    <TableCell className="text-xs text-muted-foreground">
                      {r.notes ?? "—"}
                    </TableCell>
                    <TableCell className="text-right">
                      <Button
                        variant="outline"
                        size="sm"
                        onClick={() => {
                          setStatusRoom(r);
                          setNewRoomStatus(r.operationalStatus);
                          setStatusStartDate("");
                          setStatusEndDate("");
                          setStatusReason("");
                          updateRoomStatusMutation.reset();
                        }}
                      >
                        <Wrench className="h-3.5 w-3.5" aria-hidden="true" />
                        Update Status
                      </Button>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </TabsContent>

        {/* Rates & Seasonal Rules Tab */}
        <TabsContent value="rates" className="grid gap-6 lg:grid-cols-2">
          <Card>
            <CardHeader>
              <CardTitle>Rate Plans</CardTitle>
            </CardHeader>
            <CardContent className="space-y-4">
              <form
                className="space-y-3"
                onSubmit={(e) => {
                  e.preventDefault();
                  createRatePlanMutation.mutate();
                }}
              >
                {createRatePlanMutation.error && (
                  <ErrorBanner error={createRatePlanMutation.error} />
                )}
                <div className="grid gap-3 sm:grid-cols-2">
                  <FormField id="rp-name" label="Plan name" required>
                    <Input
                      id="rp-name"
                      required
                      value={rpName}
                      onChange={(e) => setRpName(e.target.value)}
                      placeholder="Standard Flexible"
                    />
                  </FormField>
                  <FormField id="rp-code" label="Code" required>
                    <Input
                      id="rp-code"
                      required
                      value={rpCode}
                      onChange={(e) => setRpCode(e.target.value)}
                      placeholder="BAR-FLEX"
                    />
                  </FormField>
                </div>
                <div className="grid gap-3 sm:grid-cols-2">
                  <FormField id="rp-rt" label="Room type" required>
                    <SelectInput
                      id="rp-rt"
                      required
                      value={rpRoomTypeId}
                      onChange={(e) => setRpRoomTypeId(e.target.value)}
                    >
                      <option value="">Select…</option>
                      {roomTypes.map((rt) => (
                        <option key={rt.roomTypeId} value={rt.roomTypeId}>
                          {rt.name}
                        </option>
                      ))}
                    </SelectInput>
                  </FormField>
                  <FormField
                    id="rp-rate"
                    label={`Nightly rate (${activeProperty?.currency ?? "USD"})`}
                    required
                  >
                    <Input
                      id="rp-rate"
                      required
                      value={rpNightlyRate}
                      onChange={(e) => setRpNightlyRate(e.target.value)}
                    />
                  </FormField>
                </div>
                <div className="flex items-center justify-between">
                  <label className="flex items-center gap-2 text-xs font-medium">
                    <input
                      type="checkbox"
                      checked={rpRefundable}
                      onChange={(e) => setRpRefundable(e.target.checked)}
                      className="h-4 w-4 accent-primary"
                    />
                    Refundable policy
                  </label>
                  <Button type="submit" size="sm" disabled={createRatePlanMutation.isPending}>
                    Add rate plan
                  </Button>
                </div>
              </form>

              {ratePlans.length === 0 ? (
                <EmptyState title="No rate plans yet" />
              ) : (
                <ul className="divide-y divide-border rounded-md border border-border">
                  {ratePlans.map((rp) => (
                    <li
                      key={rp.ratePlanId}
                      className="flex items-center justify-between px-3 py-2 text-sm"
                    >
                      <div>
                        <div className="font-medium">{rp.name}</div>
                        <div className="font-mono text-xs text-muted-foreground">
                          {rp.code} · {rp.refundable ? "Refundable" : "Non-refundable"}
                        </div>
                      </div>
                      <div className="font-semibold">
                        {formatMoney(rp.nightlyRate)}
                      </div>
                    </li>
                  ))}
                </ul>
              )}
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardTitle>Seasonal Pricing Rules</CardTitle>
            </CardHeader>
            <CardContent className="space-y-4">
              <form
                className="space-y-3"
                onSubmit={(e) => {
                  e.preventDefault();
                  createSeasonalRuleMutation.mutate();
                }}
              >
                {createSeasonalRuleMutation.error && (
                  <ErrorBanner error={createSeasonalRuleMutation.error} />
                )}
                <FormField id="sr-name" label="Rule name" required>
                  <Input
                    id="sr-name"
                    required
                    value={srName}
                    onChange={(e) => setSrName(e.target.value)}
                    placeholder="Holiday Peak Surcharge"
                  />
                </FormField>
                <div className="grid gap-3 sm:grid-cols-2">
                  <FormField id="sr-start" label="Start date" required>
                    <DateInput
                      id="sr-start"
                      required
                      value={srStartDate}
                      onChange={(e) => setSrStartDate(e.target.value)}
                    />
                  </FormField>
                  <FormField id="sr-end" label="End date" required>
                    <DateInput
                      id="sr-end"
                      required
                      value={srEndDate}
                      onChange={(e) => setSrEndDate(e.target.value)}
                    />
                  </FormField>
                </div>
                <div className="grid gap-3 sm:grid-cols-3">
                  <FormField id="sr-rt" label="Room type">
                    <SelectInput
                      id="sr-rt"
                      value={srRoomTypeId}
                      onChange={(e) => setSrRoomTypeId(e.target.value)}
                    >
                      <option value="">All room types</option>
                      {roomTypes.map((rt) => (
                        <option key={rt.roomTypeId} value={rt.roomTypeId}>
                          {rt.name}
                        </option>
                      ))}
                    </SelectInput>
                  </FormField>
                  <FormField id="sr-type" label="Adjustment">
                    <SelectInput
                      id="sr-type"
                      value={srAdjType}
                      onChange={(e) =>
                        setSrAdjType(
                          e.target.value as "percentage" | "fixed_minor",
                        )
                      }
                    >
                      <option value="percentage">Percentage (%)</option>
                      <option value="fixed_minor">Fixed minor units</option>
                    </SelectInput>
                  </FormField>
                  <FormField id="sr-val" label="Value" required>
                    <Input
                      id="sr-val"
                      type="number"
                      required
                      value={srAdjVal}
                      onChange={(e) => setSrAdjVal(e.target.value)}
                    />
                  </FormField>
                </div>
                <Button type="submit" size="sm" disabled={createSeasonalRuleMutation.isPending}>
                  Add seasonal rule
                </Button>
              </form>

              {seasonalRules.length === 0 ? (
                <EmptyState title="No seasonal rules yet" />
              ) : (
                <ul className="divide-y divide-border rounded-md border border-border">
                  {seasonalRules.map((sr) => (
                    <li
                      key={sr.seasonalRuleId}
                      className="flex items-center justify-between px-3 py-2 text-sm"
                    >
                      <div>
                        <div className="font-medium">{sr.name}</div>
                        <div className="text-xs text-muted-foreground">
                          {sr.startDate} → {sr.endDate}
                        </div>
                      </div>
                      <span className="font-mono text-xs font-semibold">
                        {sr.adjustmentType === "percentage"
                          ? `${sr.adjustmentValue > 0 ? "+" : ""}${sr.adjustmentValue}%`
                          : `${sr.adjustmentValue} minor`}
                      </span>
                    </li>
                  ))}
                </ul>
              )}
            </CardContent>
          </Card>
        </TabsContent>

        {/* Operating Policies Tab */}
        {canReadPolicies && activeProperty && activePropertyId && (
          <TabsContent value="policies" className="space-y-6">
            <OperatingPoliciesSection
              propertyId={activePropertyId}
              propertyName={activeProperty.name}
              currency={activeProperty.currency}
              timeZone={activeProperty.timeZone}
              roomTypes={roomTypes}
            />
          </TabsContent>
        )}
      </Tabs>

      {/* Update Operational Status Dialog */}
      <Dialog
        open={Boolean(statusRoom)}
        onOpenChange={(open) => !open && setStatusRoom(null)}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>
              Update Operational Status — Room #{statusRoom?.roomNumber}
            </DialogTitle>
            <DialogDescription>
              Maintenance and out-of-service dates are validated against active reservations server-side.
            </DialogDescription>
          </DialogHeader>
          <form
            className="space-y-4"
            onSubmit={(e) => {
              e.preventDefault();
              updateRoomStatusMutation.mutate();
            }}
          >
            {updateRoomStatusMutation.error && (
              <ErrorBanner
                error={updateRoomStatusMutation.error}
                onRetry={
                  isApiError(updateRoomStatusMutation.error) &&
                  updateRoomStatusMutation.error.requiresStateRefresh
                    ? () =>
                        queryClient.invalidateQueries({
                          queryKey: queryKeys.property.all(
                            tenantId,
                            activePropertyId!,
                          ),
                        })
                    : undefined
                }
              />
            )}
            <FormField id="op-status" label="Operational status" required>
              <SelectInput
                id="op-status"
                value={newRoomStatus}
                onChange={(e) =>
                  setNewRoomStatus(e.target.value as RoomOperationalStatus)
                }
              >
                <option value="available">Available (Ready)</option>
                <option value="cleaning">Cleaning</option>
                <option value="maintenance">Maintenance</option>
                <option value="out_of_service">Out of Service</option>
              </SelectInput>
            </FormField>

            {(newRoomStatus === "maintenance" ||
              newRoomStatus === "out_of_service") && (
              <div className="grid gap-3 sm:grid-cols-2">
                <FormField id="op-start" label="From business date">
                  <DateInput
                    id="op-start"
                    value={statusStartDate}
                    onChange={(e) => setStatusStartDate(e.target.value)}
                  />
                </FormField>
                <FormField id="op-end" label="Until business date">
                  <DateInput
                    id="op-end"
                    value={statusEndDate}
                    onChange={(e) => setStatusEndDate(e.target.value)}
                  />
                </FormField>
              </div>
            )}

            <FormField id="op-reason" label="Reason / notes">
              <Input
                id="op-reason"
                value={statusReason}
                onChange={(e) => setStatusReason(e.target.value)}
                placeholder="e.g., HVAC repair or turnover inspection"
              />
            </FormField>

            <DialogFooter>
              <Button
                variant="outline"
                onClick={() => setStatusRoom(null)}
                disabled={updateRoomStatusMutation.isPending}
              >
                Cancel
              </Button>
              <Button type="submit" disabled={updateRoomStatusMutation.isPending}>
                {updateRoomStatusMutation.isPending ? "Updating…" : "Save status"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </div>
  );
}
