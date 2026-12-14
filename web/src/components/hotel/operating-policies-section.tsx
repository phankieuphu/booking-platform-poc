"use client";

import React, { useCallback, useEffect, useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  AlertTriangle,
  CheckCircle2,
  Eye,
  FilePlus2,
  History,
  Play,
  Power,
  RefreshCw,
  Save,
  Send,
  ShieldCheck,
  Trash2,
} from "lucide-react";
import { api } from "@/lib/api/client";
import { hasPermission, PERMISSIONS } from "@/lib/api/permissions";
import { isApiError } from "@/lib/api/problem";
import { queryKeys } from "@/lib/api/query-keys";
import {
  addBusinessDays,
  formatBusinessDate,
  formatMinorToMajorInput,
  formatMoney,
  formatTimestamp,
  parseMajorToMinor,
  todayBusinessDate,
} from "@/lib/format";
import {
  formatBpsToPercentInput,
  formatCancellationRuleSummary,
  formatNoShowRuleSummary,
  formatPropertyInstant,
  formatTaxBreakdownLabel,
  formatTaxRuleSummary,
  formatVersionBadge,
  parsePercentToBps,
} from "@/lib/policy-format";
import type {
  PolicyFee,
  PolicyFeeKind,
  PolicyOverview,
  PolicyPreview,
  PolicyRules,
  PolicyTaxMode,
  PolicyVersion,
  RoomType,
  UUID,
} from "@/lib/api/types";
import { useSession } from "@/lib/auth/session-context";
import { ConfirmDialog } from "@/components/shared/confirm-dialog";
import { FormField } from "@/components/shared/form-field";
import { DateInput } from "@/components/shared/page-header";
import { CursorPaginationBar } from "@/components/shared/pagination-bar";
import {
  EmptyState,
  ErrorBanner,
  LoadingState,
  SuccessBanner,
} from "@/components/shared/state-views";
import { StatusBadge } from "@/components/shared/status-badge";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input, SelectInput, Textarea } from "@/components/ui/input";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";

function cloneRules(rules: PolicyRules): PolicyRules {
  return {
    tax: { ...rules.tax },
    cancellation: {
      cutoff: rules.cancellation.cutoff ? { ...rules.cancellation.cutoff } : null,
      feeBeforeCutoff: { ...rules.cancellation.feeBeforeCutoff },
      feeAfterCutoff: { ...rules.cancellation.feeAfterCutoff },
    },
    noShow: {
      earliestLocalTime: rules.noShow.earliestLocalTime,
      fee: { ...rules.noShow.fee },
    },
    invoice: { ...rules.invoice },
  };
}

function normalizeFeeForKind(kind: PolicyFeeKind, current: PolicyFee): PolicyFee {
  if (kind === "none" || kind === "first_night") {
    return { kind };
  }
  if (kind === "percent_of_room_total") {
    return { kind, bps: current.bps && current.bps > 0 ? current.bps : 5000 };
  }
  return {
    kind: "fixed",
    amountMinor: current.amountMinor && current.amountMinor > 0 ? current.amountMinor : 5000,
  };
}

interface FeeEditorProps {
  idPrefix: string;
  label: string;
  fee: PolicyFee;
  currency: string;
  disabled?: boolean;
  errorPrefix: string;
  fieldErrors: Record<string, string>;
  onChange: (next: PolicyFee) => void;
  onValidityChange?: (valid: boolean) => void;
}

function FeeEditor({
  idPrefix,
  label,
  fee,
  currency,
  disabled,
  errorPrefix,
  fieldErrors,
  onChange,
  onValidityChange,
}: FeeEditorProps) {
  const [pctText, setPctText] = useState(
    fee.bps !== undefined ? formatBpsToPercentInput(fee.bps) : "50",
  );
  const [fixedText, setFixedText] = useState(
    fee.amountMinor !== undefined
      ? formatMinorToMajorInput(fee.amountMinor, currency)
      : formatMinorToMajorInput(5000, currency),
  );

  // Sync text from props only when the external value diverges from what the
  // user has typed (e.g. server reload or switching fee kind), so typing
  // multi-digit or decimal values like "75.50" or "12.05" is never overwritten.
  useEffect(() => {
    if (fee.kind === "percent_of_room_total" && fee.bps !== undefined) {
      setPctText((prev) =>
        parsePercentToBps(prev) === fee.bps
          ? prev
          : formatBpsToPercentInput(fee.bps!),
      );
    }
    if (fee.kind === "fixed" && fee.amountMinor !== undefined) {
      setFixedText((prev) =>
        parseMajorToMinor(prev, currency) === fee.amountMinor
          ? prev
          : formatMinorToMajorInput(fee.amountMinor!, currency),
      );
    }
  }, [fee.kind, fee.bps, fee.amountMinor, currency]);

  const parsedPctBps =
    fee.kind === "percent_of_room_total" ? parsePercentToBps(pctText) : null;
  const localPctError =
    fee.kind === "percent_of_room_total" &&
    (parsedPctBps === null || parsedPctBps < 1)
      ? "Enter a percentage between 0.01 and 100."
      : undefined;

  const parsedFixedMinor =
    fee.kind === "fixed" ? parseMajorToMinor(fixedText, currency) : null;
  const localFixedError =
    fee.kind === "fixed" &&
    (parsedFixedMinor === null || parsedFixedMinor < 1)
      ? "Enter a positive amount."
      : undefined;

  const isFeeInputValid = !localPctError && !localFixedError;
  useEffect(() => {
    onValidityChange?.(isFeeInputValid);
  }, [isFeeInputValid, onValidityChange]);

  const kindError = fieldErrors[`${errorPrefix}.kind`];
  const bpsError = localPctError ?? fieldErrors[`${errorPrefix}.bps`];
  const amtError = localFixedError ?? fieldErrors[`${errorPrefix}.amountMinor`];

  return (
    <div className="space-y-3 rounded-md border border-border bg-secondary/20 p-3">
      <div className="grid gap-3 sm:grid-cols-2">
        <FormField id={`${idPrefix}-kind`} label={label} error={kindError}>
          <SelectInput
            id={`${idPrefix}-kind`}
            disabled={disabled}
            value={fee.kind}
            onChange={(e) => {
              const nextKind = e.target.value as PolicyFeeKind;
              onChange(normalizeFeeForKind(nextKind, fee));
            }}
          >
            <option value="none">No fee (free)</option>
            <option value="first_night">First night (room + tax)</option>
            <option value="percent_of_room_total">Percent of room total</option>
            <option value="fixed">Fixed fee per booking</option>
          </SelectInput>
        </FormField>

        {fee.kind === "percent_of_room_total" && (
          <FormField
            id={`${idPrefix}-bps`}
            label="Percentage of room total (%)"
            hint="0.01% to 100%, excluding tax"
            error={bpsError}
          >
            <Input
              id={`${idPrefix}-bps`}
              disabled={disabled}
              inputMode="decimal"
              value={pctText}
              hasError={Boolean(bpsError)}
              onChange={(e) => {
                setPctText(e.target.value);
                const bps = parsePercentToBps(e.target.value);
                if (bps !== null && bps >= 1) {
                  onChange({ kind: "percent_of_room_total", bps });
                }
              }}
            />
          </FormField>
        )}

        {fee.kind === "fixed" && (
          <FormField
            id={`${idPrefix}-amt`}
            label={`Fixed fee (${currency})`}
            hint="Charged once per booking"
            error={amtError}
          >
            <Input
              id={`${idPrefix}-amt`}
              disabled={disabled}
              inputMode="decimal"
              value={fixedText}
              hasError={Boolean(amtError)}
              onChange={(e) => {
                setFixedText(e.target.value);
                const minor = parseMajorToMinor(e.target.value, currency);
                if (minor !== null && minor >= 1) {
                  onChange({ kind: "fixed", amountMinor: minor });
                }
              }}
            />
          </FormField>
        )}
      </div>
    </div>
  );
}

function RulesReadOnlySummary({
  rules,
  currency,
  timeZone,
}: {
  rules: PolicyRules;
  currency: string;
  timeZone: string;
}) {
  return (
    <dl className="grid gap-3 text-sm sm:grid-cols-2">
      <div className="rounded-md border border-border bg-secondary/20 p-3">
        <dt className="text-xs font-semibold uppercase tracking-wider text-muted-foreground">
          Tax
        </dt>
        <dd className="mt-1 font-medium">{formatTaxRuleSummary(rules.tax)}</dd>
        <dd className="mt-0.5 text-xs text-muted-foreground">
          Rounding: per-night half away from zero
        </dd>
      </div>
      <div className="rounded-md border border-border bg-secondary/20 p-3">
        <dt className="text-xs font-semibold uppercase tracking-wider text-muted-foreground">
          Invoice Numbering
        </dt>
        <dd className="mt-1 font-mono font-medium">
          {rules.invoice.prefix}
          {"0".repeat(Math.max(1, rules.invoice.minDigits - 1))}1
        </dd>
        <dd className="mt-0.5 text-xs text-muted-foreground">
          Prefix &ldquo;{rules.invoice.prefix}&rdquo; · min {rules.invoice.minDigits} digits
          (sequence continues)
        </dd>
      </div>
      <div className="rounded-md border border-border bg-secondary/20 p-3">
        <dt className="text-xs font-semibold uppercase tracking-wider text-muted-foreground">
          Cancellation
        </dt>
        <dd className="mt-1">
          {formatCancellationRuleSummary(rules.cancellation, currency, timeZone)}
        </dd>
      </div>
      <div className="rounded-md border border-border bg-secondary/20 p-3">
        <dt className="text-xs font-semibold uppercase tracking-wider text-muted-foreground">
          No-Show
        </dt>
        <dd className="mt-1">
          {formatNoShowRuleSummary(rules.noShow, currency, timeZone)}
        </dd>
      </div>
    </dl>
  );
}

export interface OperatingPoliciesSectionProps {
  propertyId: UUID;
  propertyName: string;
  currency: string;
  timeZone: string;
  roomTypes?: RoomType[];
}

export function OperatingPoliciesSection({
  propertyId,
  propertyName,
  currency,
  timeZone,
  roomTypes = [],
}: OperatingPoliciesSectionProps) {
  const { session } = useSession();
  const tenantId = session?.tenantId ?? null;
  const queryClient = useQueryClient();

  const canRead = hasPermission(session, PERMISSIONS.POLICIES_READ);
  const canWrite = hasPermission(session, PERMISSIONS.POLICIES_WRITE);
  const canPublish = hasPermission(session, PERMISSIONS.POLICIES_PUBLISH);

  const [notice, setNotice] = useState<{ message: string; detail?: string } | null>(null);

  // Local editable draft state
  const [draftRules, setDraftRules] = useState<PolicyRules | null>(null);
  const [taxRateText, setTaxRateText] = useState("0");
  const [feeValidity, setFeeValidity] = useState({
    cancelBefore: true,
    cancelAfter: true,
    noShow: true,
  });
  const handleCancelBeforeValidity = useCallback((valid: boolean) => {
    setFeeValidity((prev) =>
      prev.cancelBefore === valid ? prev : { ...prev, cancelBefore: valid },
    );
  }, []);
  const handleCancelAfterValidity = useCallback((valid: boolean) => {
    setFeeValidity((prev) =>
      prev.cancelAfter === valid ? prev : { ...prev, cancelAfter: valid },
    );
  }, []);
  const handleNoShowValidity = useCallback((valid: boolean) => {
    setFeeValidity((prev) =>
      prev.noShow === valid ? prev : { ...prev, noShow: valid },
    );
  }, []);
  const [loadedDraftId, setLoadedDraftId] = useState<UUID | null>(null);
  const [loadedRevision, setLoadedRevision] = useState<number>(1);
  const [isDirty, setIsDirty] = useState(false);

  // Concurrent edit (409 STALE_REVISION) recovery state
  const [staleConflict, setStaleConflict] = useState<{
    serverRevision?: number;
    detail: string;
    latestServerRules?: PolicyRules;
  } | null>(null);

  // Create draft base selection
  const [basedOnVersionId, setBasedOnVersionId] = useState<string>("");

  // Preview form state
  const defaultArrival = useMemo(() => addBusinessDays(todayBusinessDate(), 7), []);
  const defaultDeparture = useMemo(() => addBusinessDays(defaultArrival, 3), [defaultArrival]);
  const [previewArrival, setPreviewArrival] = useState(defaultArrival);
  const [previewDeparture, setPreviewDeparture] = useState(defaultDeparture);
  const [previewRooms, setPreviewRooms] = useState("2");
  const [previewRateSource, setPreviewRateSource] = useState<"custom" | "room_type">("custom");
  const [previewRoomTypeId, setPreviewRoomTypeId] = useState<string>("");
  const [previewNightlyMajor, setPreviewNightlyMajor] = useState(
    formatMinorToMajorInput(20000, currency),
  );
  const [previewCompareVersionId, setPreviewCompareVersionId] = useState<string>("");
  const [previewResult, setPreviewResult] = useState<PolicyPreview | null>(null);

  // Publish modal state
  const [publishOpen, setPublishOpen] = useState(false);
  const [effectiveMode, setEffectiveMode] = useState<"now" | "date" | "instant">("date");
  const [publishEffectiveDate, setPublishEffectiveDate] = useState(() =>
    addBusinessDays(todayBusinessDate(), 1),
  );
  const [publishEffectiveFrom, setPublishEffectiveFrom] = useState("");
  const [publishReason, setPublishReason] = useState("");
  const [publishSignOffRef, setPublishSignOffRef] = useState("");

  // Discard draft modal state
  const [discardOpen, setDiscardOpen] = useState(false);

  // Activation modal state
  const [activationOpen, setActivationOpen] = useState(false);
  const [activationTarget, setActivationTarget] = useState<boolean>(true);
  const [activationReason, setActivationReason] = useState("");

  // History pagination state
  const [historyCursorStack, setHistoryCursorStack] = useState<Array<string | undefined>>([
    undefined,
  ]);
  const currentHistoryCursor = historyCursorStack[historyCursorStack.length - 1];

  // Version inspector modal state
  const [inspectVersionId, setInspectVersionId] = useState<UUID | null>(null);

  // Reset local editor when switching property
  useEffect(() => {
    setDraftRules(null);
    setLoadedDraftId(null);
    setLoadedRevision(1);
    setIsDirty(false);
    setStaleConflict(null);
    setPreviewResult(null);
    setNotice(null);
    setHistoryCursorStack([undefined]);
    setPreviewNightlyMajor(formatMinorToMajorInput(20000, currency));
  }, [propertyId, currency]);

  const overviewQuery = useQuery({
    queryKey: queryKeys.property.policiesOverview(tenantId, propertyId),
    queryFn: () => api.getPolicyOverview(propertyId),
    enabled: Boolean(propertyId) && canRead,
  });

  const historyQuery = useQuery({
    queryKey: queryKeys.property.policiesHistory(tenantId, propertyId, {
      cursor: currentHistoryCursor ?? "",
      limit: 10,
    }),
    queryFn: () =>
      api.listPolicyHistory(propertyId, {
        cursor: currentHistoryCursor,
        limit: 10,
      }),
    enabled: Boolean(propertyId) && canRead,
  });

  const inspectVersionQuery = useQuery({
    queryKey: inspectVersionId
      ? queryKeys.property.policyVersion(tenantId, propertyId, inspectVersionId)
      : ["disabled"],
    queryFn: () => api.getPolicyVersion(propertyId, inspectVersionId!),
    enabled: Boolean(inspectVersionId) && canRead,
  });

  const overview = overviewQuery.data;
  const serverDraft = overview?.draft ?? null;

  // Sync server draft into local editor when clean or when a new draft is created
  useEffect(() => {
    if (!serverDraft) {
      if (loadedDraftId !== null) {
        setDraftRules(null);
        setLoadedDraftId(null);
        setLoadedRevision(1);
        setIsDirty(false);
        setStaleConflict(null);
      }
      return;
    }

    const isNewDraft = loadedDraftId !== serverDraft.policyVersionId;
    if (isNewDraft || (!isDirty && serverDraft.revision > loadedRevision)) {
      setDraftRules(cloneRules(serverDraft.rules));
      setTaxRateText(formatBpsToPercentInput(serverDraft.rules.tax.rateBps));
      setLoadedDraftId(serverDraft.policyVersionId);
      setLoadedRevision(serverDraft.revision);
      setIsDirty(false);
      setStaleConflict(null);
    }
  }, [serverDraft, loadedDraftId, loadedRevision, isDirty]);

  const invalidatePolicies = async () => {
    await queryClient.invalidateQueries({
      queryKey: queryKeys.property.policiesOverview(tenantId, propertyId),
    });
    await queryClient.invalidateQueries({
      queryKey: ["tenant", tenantId, "property", propertyId, "policies", "history"],
    });
  };

  const updateLocalRules = (updater: (prev: PolicyRules) => PolicyRules) => {
    setDraftRules((prev) => {
      if (!prev) return prev;
      return updater(prev);
    });
    setIsDirty(true);
    setNotice(null);
  };

  const createDraftMutation = useMutation({
    mutationFn: () =>
      api.createPolicyDraft(
        propertyId,
        basedOnVersionId ? { basedOnVersionId } : {},
      ),
    onSuccess: async (created) => {
      setDraftRules(cloneRules(created.rules));
      setTaxRateText(formatBpsToPercentInput(created.rules.tax.rateBps));
      setLoadedDraftId(created.policyVersionId);
      setLoadedRevision(created.revision);
      setIsDirty(false);
      setStaleConflict(null);
      setPreviewResult(null);
      setNotice({
        message: "Policy draft created",
        detail: `Editing revision ${created.revision}. Save and preview before publishing.`,
      });
      await invalidatePolicies();
    },
  });

  const saveDraftMutation = useMutation({
    mutationFn: () => {
      if (!serverDraft || !draftRules) {
        throw new Error("No open policy draft to save");
      }
      return api.updatePolicyDraft(propertyId, serverDraft.policyVersionId, {
        revision: loadedRevision,
        rules: draftRules,
      });
    },
    onSuccess: async (updated) => {
      queryClient.setQueryData<PolicyOverview | undefined>(
        queryKeys.property.policiesOverview(tenantId, propertyId),
        (prev) => (prev ? { ...prev, draft: updated } : prev),
      );
      setDraftRules(cloneRules(updated.rules));
      setTaxRateText(formatBpsToPercentInput(updated.rules.tax.rateBps));
      setLoadedRevision(updated.revision);
      setIsDirty(false);
      setStaleConflict(null);
      setNotice({
        message: `Draft saved (revision ${updated.revision})`,
        detail: "Run a booking preview to verify taxes, cutoffs, fees, and invoice numbering.",
      });
      await invalidatePolicies();
    },
    onError: (err) => {
      if (isApiError(err) && err.code === "STALE_REVISION") {
        setStaleConflict({
          serverRevision:
            typeof err.problem.currentRevision === "number"
              ? err.problem.currentRevision
              : undefined,
          detail: err.detail,
        });
      }
    },
  });

  const discardDraftMutation = useMutation({
    mutationFn: () => {
      if (!serverDraft) throw new Error("No open policy draft");
      return api.discardPolicyDraft(propertyId, serverDraft.policyVersionId, {
        revision: loadedRevision,
      });
    },
    onSuccess: async () => {
      setDiscardOpen(false);
      setDraftRules(null);
      setLoadedDraftId(null);
      setIsDirty(false);
      setStaleConflict(null);
      setPreviewResult(null);
      setNotice({ message: "Policy draft discarded" });
      await invalidatePolicies();
    },
    onError: (err) => {
      if (isApiError(err) && err.code === "STALE_REVISION") {
        setDiscardOpen(false);
        setStaleConflict({
          serverRevision:
            typeof err.problem.currentRevision === "number"
              ? err.problem.currentRevision
              : undefined,
          detail: err.detail,
        });
      }
    },
  });

  const previewMutation = useMutation({
    mutationFn: async (opts?: { saveFirst?: boolean }) => {
      if (!serverDraft) throw new Error("No open policy draft");
      if (opts?.saveFirst && isDirty && draftRules) {
        const saved = await api.updatePolicyDraft(
          propertyId,
          serverDraft.policyVersionId,
          {
            revision: loadedRevision,
            rules: draftRules,
          },
        );
        queryClient.setQueryData<PolicyOverview | undefined>(
          queryKeys.property.policiesOverview(tenantId, propertyId),
          (prev) => (prev ? { ...prev, draft: saved } : prev),
        );
        setLoadedRevision(saved.revision);
        setIsDirty(false);
        setStaleConflict(null);
      }
      const roomsCount = Math.max(1, Math.min(10, Number(previewRooms) || 1));
      const payload =
        previewRateSource === "room_type" && previewRoomTypeId
          ? {
              arrival: previewArrival,
              departure: previewDeparture,
              rooms: roomsCount,
              roomTypeId: previewRoomTypeId,
              ...(previewCompareVersionId
                ? { compareToVersionId: previewCompareVersionId }
                : {}),
            }
          : {
              arrival: previewArrival,
              departure: previewDeparture,
              rooms: roomsCount,
              nightlyRateMinor:
                parseMajorToMinor(previewNightlyMajor, currency) ?? 0,
              ...(previewCompareVersionId
                ? { compareToVersionId: previewCompareVersionId }
                : {}),
            };
      return api.previewPolicyDraft(
        propertyId,
        serverDraft.policyVersionId,
        payload,
      );
    },
    onSuccess: async (preview) => {
      setPreviewResult(preview);
      await invalidatePolicies();
    },
    onError: (err) => {
      if (isApiError(err) && err.code === "STALE_REVISION") {
        setStaleConflict({
          serverRevision:
            typeof err.problem.currentRevision === "number"
              ? err.problem.currentRevision
              : undefined,
          detail: err.detail,
        });
      }
    },
  });

  const publishMutation = useMutation({
    mutationFn: () => {
      if (!serverDraft) throw new Error("No open policy draft");
      return api.publishPolicyDraft(propertyId, serverDraft.policyVersionId, {
        revision: loadedRevision,
        reason: publishReason.trim(),
        ...(effectiveMode === "date" && publishEffectiveDate
          ? { effectiveDate: publishEffectiveDate }
          : {}),
        ...(effectiveMode === "instant" && publishEffectiveFrom.trim()
          ? { effectiveFrom: publishEffectiveFrom.trim() }
          : {}),
        ...(publishSignOffRef.trim()
          ? { signOffReference: publishSignOffRef.trim() }
          : {}),
      });
    },
    onSuccess: async (published) => {
      setPublishOpen(false);
      setPublishReason("");
      setPublishSignOffRef("");
      setDraftRules(null);
      setLoadedDraftId(null);
      setIsDirty(false);
      setStaleConflict(null);
      setPreviewResult(null);
      setNotice({
        message: `Published policy ${formatVersionBadge(published.versionNo, published.isLegacy)}`,
        detail:
          published.state === "scheduled" && published.effectiveFrom
            ? `Scheduled for ${formatPropertyInstant(published.effectiveFrom, timeZone)} (UTC: ${published.effectiveFrom}).`
            : overview?.activation.enabled
              ? "Active now for new bookings. Existing bookings keep their pinned terms."
              : "Published on the timeline. Enable per-property activation when ready to apply it to new bookings.",
      });
      await invalidatePolicies();
    },
    onError: (err) => {
      if (isApiError(err) && err.code === "STALE_REVISION") {
        setPublishOpen(false);
        setStaleConflict({
          serverRevision:
            typeof err.problem.currentRevision === "number"
              ? err.problem.currentRevision
              : undefined,
          detail: err.detail,
        });
      }
    },
  });

  const activationMutation = useMutation({
    mutationFn: () =>
      api.setPolicyActivation(propertyId, {
        enabled: activationTarget,
        reason: activationReason.trim(),
      }),
    onSuccess: async (updatedOverview: PolicyOverview) => {
      queryClient.setQueryData(
        queryKeys.property.policiesOverview(tenantId, propertyId),
        updatedOverview,
      );
      setActivationOpen(false);
      setActivationReason("");
      setNotice({
        message: updatedOverview.activation.enabled
          ? "Configured operating policies activated for new bookings"
          : "Reverted new bookings to the legacy baseline policy",
        detail:
          "Existing holds and reservations retain the exact terms they were quoted under.",
      });
      await invalidatePolicies();
    },
  });

  // Conflict recovery actions
  const handleReloadKeepEdits = async () => {
    const res = await overviewQuery.refetch();
    const latest = res.data?.draft;
    if (!latest) {
      setStaleConflict(null);
      setDraftRules(null);
      setLoadedDraftId(null);
      setIsDirty(false);
      setNotice({
        message: "Draft is no longer open",
        detail: "Another staff member published or discarded the draft.",
      });
      return;
    }
    setLoadedRevision(latest.revision);
    setStaleConflict({
      serverRevision: latest.revision,
      detail: `Rebased onto server revision ${latest.revision}. Review your values and click Save Draft to apply them.`,
      latestServerRules: latest.rules,
    });
    saveDraftMutation.reset();
  };

  const handleDiscardLocalAndReload = async () => {
    const res = await overviewQuery.refetch();
    const latest = res.data?.draft;
    if (latest) {
      setDraftRules(cloneRules(latest.rules));
      setTaxRateText(formatBpsToPercentInput(latest.rules.tax.rateBps));
      setLoadedDraftId(latest.policyVersionId);
      setLoadedRevision(latest.revision);
    } else {
      setDraftRules(null);
      setLoadedDraftId(null);
    }
    setIsDirty(false);
    setStaleConflict(null);
    saveDraftMutation.reset();
    setNotice({
      message: "Reloaded latest draft from server",
      detail: "Your unsaved local edits were discarded.",
    });
  };

  if (!canRead) {
    return (
      <EmptyState
        icon={<ShieldCheck className="h-5 w-5" />}
        title="Operating policy access required"
        description="Your role does not include policies.read permission for this property."
      />
    );
  }

  if (overviewQuery.isLoading) {
    return <LoadingState label="Loading property operating policies…" />;
  }

  if (overviewQuery.error) {
    return (
      <ErrorBanner
        error={overviewQuery.error}
        title="Could not load property operating policies"
        onRetry={() => overviewQuery.refetch()}
      />
    );
  }

  if (!overview) {
    return <EmptyState title="No operating policy data available" />;
  }

  const draftFieldErrors = isApiError(saveDraftMutation.error)
    ? saveDraftMutation.error.fieldErrors
    : {};
  const localTaxRateError =
    draftRules && parsePercentToBps(taxRateText) === null
      ? "Enter a valid percentage between 0 and 100 (up to 2 decimals)."
      : undefined;
  const hasInvalidDraftNumericInputs = Boolean(
    localTaxRateError ||
      !feeValidity.cancelBefore ||
      (draftRules?.cancellation.cutoff && !feeValidity.cancelAfter) ||
      !feeValidity.noShow,
  );
  const publishFieldErrors = isApiError(publishMutation.error)
    ? publishMutation.error.fieldErrors
    : {};
  const activationFieldErrors = isApiError(activationMutation.error)
    ? activationMutation.error.fieldErrors
    : {};

  const effectiveTimeZone = overview.timeZone || timeZone;
  const historyItems = historyQuery.data?.items ?? [];
  const nextHistoryCursor = historyQuery.data?.nextCursor ?? null;

  const comparableVersions: PolicyVersion[] = [
    overview.appliesToNewBookings,
    ...(overview.current.policyVersionId !==
    overview.appliesToNewBookings.policyVersionId
      ? [overview.current]
      : []),
    ...overview.scheduled,
  ];

  return (
    <div className="space-y-6" data-testid="operating-policies-section">
      {notice && (
        <SuccessBanner message={notice.message} detail={notice.detail} />
      )}

      {/* Per-property Activation & Live Policy Status */}
      <Card>
        <CardHeader>
          <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
            <div className="space-y-1">
              <div className="flex flex-wrap items-center gap-2">
                <CardTitle>Operating Policies — {propertyName}</CardTitle>
                <Badge
                  variant={overview.activation.enabled ? "success" : "warning"}
                >
                  {overview.activation.enabled
                    ? "Published Policy Active"
                    : "Legacy Baseline Active"}
                </Badge>
              </div>
              <CardDescription>
                Time zone: <span className="font-mono">{effectiveTimeZone}</span> ·
                Currency: <span className="font-mono">{currency}</span> · Evaluated{" "}
                {formatTimestamp(overview.evaluatedAt, effectiveTimeZone)}. Published
                versions are immutable and pinned to every quote and booking.
              </CardDescription>
            </div>
            {canPublish ? (
              <Button
                variant={overview.activation.enabled ? "outline" : "default"}
                size="sm"
                onClick={() => {
                  activationMutation.reset();
                  setActivationTarget(!overview.activation.enabled);
                  setActivationReason("");
                  setActivationOpen(true);
                }}
              >
                <Power className="h-4 w-4" aria-hidden="true" />
                {overview.activation.enabled
                  ? "Disable Activation"
                  : "Enable Activation"}
              </Button>
            ) : (
              <Badge variant="outline">
                {canWrite
                  ? "Draft access (publishing requires policies.publish)"
                  : "Read-only access"}
              </Badge>
            )}
          </div>
        </CardHeader>
        <CardContent className="space-y-5">
          {!overview.activation.enabled && (
            <div
              role="note"
              className="rounded-lg border border-amber-200 bg-amber-50 p-3.5 text-sm text-amber-950"
            >
              <strong>Per-property activation is off.</strong> New quotes,
              bookings, and invoices use the legacy baseline policy until an
              authorized publisher enables activation. Switching activation off
              later affects only new transactions — existing bookings keep their
              pinned terms.
            </div>
          )}

          {/* Currently Applying Policy */}
          <div className="space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-2">
                <h3 className="text-sm font-semibold">
                  Applies to New Bookings Now
                </h3>
                <StatusBadge
                  status={
                    overview.appliesToNewBookings.isLegacy ? "legacy" : "current"
                  }
                />
                <span className="font-mono text-xs text-muted-foreground">
                  {formatVersionBadge(
                    overview.appliesToNewBookings.versionNo,
                    overview.appliesToNewBookings.isLegacy,
                  )}
                </span>
              </div>
              {overview.appliesToNewBookings.publishedAt && (
                <span className="text-xs text-muted-foreground">
                  Published{" "}
                  {formatTimestamp(overview.appliesToNewBookings.publishedAt)} UTC
                  {overview.appliesToNewBookings.publishedBy
                    ? ` by ${overview.appliesToNewBookings.publishedBy}`
                    : ""}
                </span>
              )}
            </div>
            <RulesReadOnlySummary
              rules={overview.appliesToNewBookings.rules}
              currency={currency}
              timeZone={effectiveTimeZone}
            />
          </div>

          {/* Current timeline version if activation is off and a newer version is published */}
          {overview.current.policyVersionId !==
            overview.appliesToNewBookings.policyVersionId && (
            <div className="space-y-3 border-t border-border pt-4">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex flex-wrap items-center gap-2">
                  <h3 className="text-sm font-semibold">
                    Latest Published Timeline Version (Waiting for Activation)
                  </h3>
                  <StatusBadge status={overview.current.state} />
                  <span className="font-mono text-xs text-muted-foreground">
                    {formatVersionBadge(
                      overview.current.versionNo,
                      overview.current.isLegacy,
                    )}
                  </span>
                </div>
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() =>
                    setInspectVersionId(overview.current.policyVersionId)
                  }
                >
                  <Eye className="h-3.5 w-3.5" aria-hidden="true" />
                  Inspect rules
                </Button>
              </div>
              <p className="text-xs text-muted-foreground">
                Effective from{" "}
                {overview.current.effectiveFrom
                  ? formatPropertyInstant(
                      overview.current.effectiveFrom,
                      effectiveTimeZone,
                    )
                  : "—"}{" "}
                {overview.current.publishReason
                  ? `· Reason: ${overview.current.publishReason}`
                  : ""}
                {overview.current.signOffReference
                  ? ` · Sign-off: ${overview.current.signOffReference}`
                  : ""}
              </p>
            </div>
          )}

          {/* Scheduled Future Versions */}
          <div className="space-y-2 border-t border-border pt-4">
            <h3 className="text-sm font-semibold">
              Scheduled Future Versions ({overview.scheduled.length})
            </h3>
            {overview.scheduled.length === 0 ? (
              <p className="text-xs text-muted-foreground">
                No future policy publications are currently scheduled.
              </p>
            ) : (
              <div className="overflow-x-auto">
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>Version</TableHead>
                      <TableHead>Effective Date (Local)</TableHead>
                      <TableHead>Effective Instant (UTC)</TableHead>
                      <TableHead>Publisher &amp; Reason</TableHead>
                      <TableHead className="text-right">Rules</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {overview.scheduled.map((ver) => (
                      <TableRow key={ver.policyVersionId}>
                        <TableCell className="whitespace-nowrap">
                          <div className="flex items-center gap-2">
                            <span className="font-mono text-xs font-semibold">
                              v{ver.versionNo}
                            </span>
                            <StatusBadge status={ver.state} />
                          </div>
                        </TableCell>
                        <TableCell className="whitespace-nowrap text-xs">
                          {formatBusinessDate(ver.effectiveDate)}
                        </TableCell>
                        <TableCell className="whitespace-nowrap font-mono text-xs">
                          {ver.effectiveFrom ?? "—"}
                        </TableCell>
                        <TableCell className="text-xs">
                          <div className="font-medium">
                            {ver.publishReason || "—"}
                          </div>
                          <div className="text-muted-foreground">
                            {ver.publishedBy ?? "system"}
                            {ver.signOffReference
                              ? ` · Ref: ${ver.signOffReference}`
                              : ""}
                          </div>
                        </TableCell>
                        <TableCell className="text-right">
                          <Button
                            size="sm"
                            variant="outline"
                            onClick={() =>
                              setInspectVersionId(ver.policyVersionId)
                            }
                          >
                            <Eye className="h-3.5 w-3.5" aria-hidden="true" />
                            Inspect
                          </Button>
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </div>
            )}
          </div>
        </CardContent>
      </Card>

      {/* Draft Editor & Representative Booking Preview */}
      <Card>
        <CardHeader>
          <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
            <div>
              <div className="flex flex-wrap items-center gap-2">
                <CardTitle>Policy Draft &amp; Booking Preview</CardTitle>
                {serverDraft && (
                  <>
                    <StatusBadge status="draft" />
                    <Badge variant="outline" className="font-mono">
                      Rev {loadedRevision}
                    </Badge>
                    {isDirty && <Badge variant="warning">Unsaved edits</Badge>}
                  </>
                )}
              </div>
              <CardDescription>
                Edit rules in a property draft, test them against a representative
                booking, then publish with an effective date and audit reason.
              </CardDescription>
            </div>
            {serverDraft && canWrite && (
              <div className="flex flex-wrap items-center gap-2">
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() => {
                    discardDraftMutation.reset();
                    setDiscardOpen(true);
                  }}
                >
                  <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                  Discard Draft
                </Button>
                {canPublish && (
                  <Button
                    size="sm"
                    onClick={() => {
                      publishMutation.reset();
                      setPublishOpen(true);
                    }}
                  >
                    <Send className="h-3.5 w-3.5" aria-hidden="true" />
                    Publish Draft…
                  </Button>
                )}
              </div>
            )}
          </div>
        </CardHeader>
        <CardContent className="space-y-6">
          {!serverDraft ? (
            <div className="space-y-4">
              {createDraftMutation.error && (
                <ErrorBanner
                  error={createDraftMutation.error}
                  onRetry={() => overviewQuery.refetch()}
                />
              )}
              <EmptyState
                icon={<FilePlus2 className="h-5 w-5" />}
                title="No open policy draft"
                description={
                  canWrite
                    ? "Create a draft copied from the current or scheduled policy to prepare tax, cancellation, no-show, or invoice numbering updates."
                    : "There is currently no open draft for this property."
                }
                action={
                  canWrite ? (
                    <div className="flex flex-col items-center gap-3 sm:flex-row">
                      <SelectInput
                        aria-label="Base draft on policy version"
                        className="w-64"
                        value={basedOnVersionId}
                        onChange={(e) => setBasedOnVersionId(e.target.value)}
                      >
                        <option value="">
                          Copy current version (
                          {formatVersionBadge(
                            overview.current.versionNo,
                            overview.current.isLegacy,
                          )}
                          )
                        </option>
                        {overview.scheduled.map((ver) => (
                          <option
                            key={ver.policyVersionId}
                            value={ver.policyVersionId}
                          >
                            Copy scheduled v{ver.versionNo} (
                            {formatBusinessDate(ver.effectiveDate)})
                          </option>
                        ))}
                      </SelectInput>
                      <Button
                        disabled={createDraftMutation.isPending}
                        onClick={() => createDraftMutation.mutate()}
                      >
                        <FilePlus2 className="h-4 w-4" aria-hidden="true" />
                        {createDraftMutation.isPending
                          ? "Creating draft…"
                          : "Create Policy Draft"}
                      </Button>
                    </div>
                  ) : undefined
                }
              />
            </div>
          ) : draftRules ? (
            <div className="space-y-6">
              {/* Recoverable Stale Revision Conflict Banner */}
              {staleConflict && (
                <div
                  role="alert"
                  data-testid="stale-revision-banner"
                  className="space-y-3 rounded-lg border border-amber-300 bg-amber-50 p-4 text-sm text-amber-950"
                >
                  <div className="flex items-start gap-2.5">
                    <AlertTriangle
                      className="mt-0.5 h-5 w-5 shrink-0 text-amber-700"
                      aria-hidden="true"
                    />
                    <div className="space-y-1">
                      <p className="font-semibold">
                        Concurrent edit conflict — revision{" "}
                        {staleConflict.serverRevision ?? "updated"} is now on the
                        server
                      </p>
                      <p>{staleConflict.detail}</p>
                      <p className="text-xs text-amber-900">
                        Your unsaved form edits are still preserved below. Reload the
                        latest revision to reapply your changes, or discard your local
                        edits to view the server draft.
                      </p>
                    </div>
                  </div>
                  {staleConflict.latestServerRules && (
                    <div className="rounded-md border border-amber-200 bg-white/80 p-3 text-xs">
                      <p className="mb-1.5 font-semibold text-foreground">
                        Latest server draft summary (Rev {staleConflict.serverRevision}):
                      </p>
                      <ul className="space-y-0.5 text-muted-foreground">
                        <li>
                          Tax: {formatTaxRuleSummary(staleConflict.latestServerRules.tax)}
                        </li>
                        <li>
                          Cancellation:{" "}
                          {formatCancellationRuleSummary(
                            staleConflict.latestServerRules.cancellation,
                            currency,
                            effectiveTimeZone,
                          )}
                        </li>
                        <li>
                          No-show:{" "}
                          {formatNoShowRuleSummary(
                            staleConflict.latestServerRules.noShow,
                            currency,
                            effectiveTimeZone,
                          )}
                        </li>
                        <li>
                          Invoice: prefix &ldquo;
                          {staleConflict.latestServerRules.invoice.prefix}&rdquo;, min{" "}
                          {staleConflict.latestServerRules.invoice.minDigits} digits
                        </li>
                      </ul>
                    </div>
                  )}
                  <div className="flex flex-wrap gap-2">
                    <Button
                      size="sm"
                      onClick={handleReloadKeepEdits}
                      disabled={overviewQuery.isFetching}
                    >
                      <RefreshCw className="h-3.5 w-3.5" aria-hidden="true" />
                      Reload latest &amp; keep my edits
                    </Button>
                    <Button
                      size="sm"
                      variant="outline"
                      onClick={handleDiscardLocalAndReload}
                      disabled={overviewQuery.isFetching}
                    >
                      Discard my edits &amp; load server draft
                    </Button>
                  </div>
                </div>
              )}

              {saveDraftMutation.error &&
                !(
                  isApiError(saveDraftMutation.error) &&
                  saveDraftMutation.error.code === "STALE_REVISION"
                ) && <ErrorBanner error={saveDraftMutation.error} />}

              {discardDraftMutation.error &&
                !(
                  isApiError(discardDraftMutation.error) &&
                  discardDraftMutation.error.code === "STALE_REVISION"
                ) && <ErrorBanner error={discardDraftMutation.error} />}

              {/* Draft Edit Form */}
              <form
                className="space-y-6"
                onSubmit={(e) => {
                  e.preventDefault();
                  saveDraftMutation.mutate();
                }}
              >
                {/* 1. Tax Rules */}
                <fieldset className="space-y-3 rounded-lg border border-border p-4">
                  <legend className="px-1 text-sm font-semibold">
                    Tax Calculation Rules
                  </legend>
                  <div className="grid gap-4 sm:grid-cols-3">
                    <FormField
                      id="pol-tax-mode"
                      label="Pricing mode"
                      error={draftFieldErrors["rules.tax.mode"]}
                    >
                      <SelectInput
                        id="pol-tax-mode"
                        disabled={!canWrite}
                        value={draftRules.tax.mode}
                        onChange={(e) =>
                          updateLocalRules((prev) => ({
                            ...prev,
                            tax: {
                              ...prev.tax,
                              mode: e.target.value as PolicyTaxMode,
                            },
                          }))
                        }
                      >
                        <option value="exclusive">
                          Tax-exclusive (added at checkout)
                        </option>
                        <option value="inclusive">
                          Tax-inclusive (extracted from room price)
                        </option>
                      </SelectInput>
                    </FormField>

                    <FormField
                      id="pol-tax-rate"
                      label="Tax rate (%)"
                      hint="0% to 100%, up to 2 decimal places (basis points)"
                      error={localTaxRateError ?? draftFieldErrors["rules.tax.rateBps"]}
                    >
                      <Input
                        id="pol-tax-rate"
                        disabled={!canWrite}
                        inputMode="decimal"
                        value={taxRateText}
                        hasError={Boolean(
                          localTaxRateError ?? draftFieldErrors["rules.tax.rateBps"],
                        )}
                        onChange={(e) => {
                          setTaxRateText(e.target.value);
                          setIsDirty(true);
                          setNotice(null);
                          const bps = parsePercentToBps(e.target.value);
                          if (bps !== null) {
                            updateLocalRules((prev) => ({
                              ...prev,
                              tax: { ...prev.tax, rateBps: bps },
                            }));
                          }
                        }}
                      />
                    </FormField>

                    <FormField
                      id="pol-tax-rounding"
                      label="Rounding basis"
                      hint="Integer minor units per stay night"
                    >
                      <Input
                        id="pol-tax-rounding"
                        readOnly
                        disabled
                        value="Per-night half away from zero"
                      />
                    </FormField>
                  </div>
                </fieldset>

                {/* 2. Cancellation Rules */}
                <fieldset className="space-y-4 rounded-lg border border-border p-4">
                  <legend className="px-1 text-sm font-semibold">
                    Cancellation Cutoff &amp; Fees ({effectiveTimeZone})
                  </legend>
                  <label className="flex items-center gap-2 text-sm font-medium">
                    <input
                      id="pol-cancel-has-cutoff"
                      type="checkbox"
                      disabled={!canWrite}
                      className="h-4 w-4 accent-primary"
                      checked={Boolean(draftRules.cancellation.cutoff)}
                      onChange={(e) => {
                        const checked = e.target.checked;
                        updateLocalRules((prev) => ({
                          ...prev,
                          cancellation: {
                            ...prev.cancellation,
                            cutoff: checked
                              ? { daysBeforeArrival: 1, localTime: "18:00" }
                              : null,
                          },
                        }));
                      }}
                    />
                    Apply a property-local cancellation cutoff before arrival
                  </label>

                  {draftRules.cancellation.cutoff && (
                    <div className="grid gap-4 sm:grid-cols-2">
                      <FormField
                        id="pol-cancel-days"
                        label="Days before arrival"
                        hint="0 = arrival day; 1 = day before arrival"
                        error={
                          draftFieldErrors["rules.cancellation.cutoff.daysBeforeArrival"]
                        }
                      >
                        <Input
                          id="pol-cancel-days"
                          type="number"
                          min={0}
                          max={365}
                          disabled={!canWrite}
                          value={String(
                            draftRules.cancellation.cutoff.daysBeforeArrival,
                          )}
                          onChange={(e) => {
                            const val = Math.max(
                              0,
                              Math.min(365, Number(e.target.value) || 0),
                            );
                            updateLocalRules((prev) => ({
                              ...prev,
                              cancellation: {
                                ...prev.cancellation,
                                cutoff: {
                                  daysBeforeArrival: val,
                                  localTime:
                                    prev.cancellation.cutoff?.localTime ?? "18:00",
                                },
                              },
                            }));
                          }}
                        />
                      </FormField>
                      <FormField
                        id="pol-cancel-time"
                        label={`Cutoff local time (${effectiveTimeZone})`}
                        hint="HH:MM (24-hour). The cutoff instant itself counts as late; DST is honored."
                        error={
                          draftFieldErrors["rules.cancellation.cutoff.localTime"]
                        }
                      >
                        <Input
                          id="pol-cancel-time"
                          type="time"
                          disabled={!canWrite}
                          value={draftRules.cancellation.cutoff.localTime}
                          hasError={Boolean(
                            draftFieldErrors["rules.cancellation.cutoff.localTime"],
                          )}
                          onChange={(e) =>
                            updateLocalRules((prev) => ({
                              ...prev,
                              cancellation: {
                                ...prev.cancellation,
                                cutoff: {
                                  daysBeforeArrival:
                                    prev.cancellation.cutoff?.daysBeforeArrival ?? 1,
                                  localTime: e.target.value,
                                },
                              },
                            }))
                          }
                        />
                      </FormField>
                    </div>
                  )}

                  <FeeEditor
                    idPrefix="pol-cancel-before"
                    label={
                      draftRules.cancellation.cutoff
                        ? "Fee before cutoff"
                        : "Cancellation fee (always applies)"
                    }
                    fee={draftRules.cancellation.feeBeforeCutoff}
                    currency={currency}
                    disabled={!canWrite}
                    errorPrefix="rules.cancellation.feeBeforeCutoff"
                    fieldErrors={draftFieldErrors}
                    onValidityChange={handleCancelBeforeValidity}
                    onChange={(feeBeforeCutoff) =>
                      updateLocalRules((prev) => ({
                        ...prev,
                        cancellation: { ...prev.cancellation, feeBeforeCutoff },
                      }))
                    }
                  />

                  {draftRules.cancellation.cutoff && (
                    <FeeEditor
                      idPrefix="pol-cancel-after"
                      label="Fee at or after cutoff"
                      fee={draftRules.cancellation.feeAfterCutoff}
                      currency={currency}
                      disabled={!canWrite}
                      errorPrefix="rules.cancellation.feeAfterCutoff"
                      fieldErrors={draftFieldErrors}
                      onValidityChange={handleCancelAfterValidity}
                      onChange={(feeAfterCutoff) =>
                        updateLocalRules((prev) => ({
                          ...prev,
                          cancellation: { ...prev.cancellation, feeAfterCutoff },
                        }))
                      }
                    />
                  )}
                </fieldset>

                {/* 3. No-Show Rules */}
                <fieldset className="space-y-4 rounded-lg border border-border p-4">
                  <legend className="px-1 text-sm font-semibold">
                    No-Show Cutoff &amp; Fee ({effectiveTimeZone})
                  </legend>
                  <div className="max-w-xs">
                    <FormField
                      id="pol-noshow-time"
                      label="Earliest no-show local time on arrival date"
                      hint="Staff cannot mark no-show before this time without override permission."
                      error={draftFieldErrors["rules.noShow.earliestLocalTime"]}
                    >
                      <Input
                        id="pol-noshow-time"
                        type="time"
                        disabled={!canWrite}
                        value={draftRules.noShow.earliestLocalTime}
                        hasError={Boolean(
                          draftFieldErrors["rules.noShow.earliestLocalTime"],
                        )}
                        onChange={(e) =>
                          updateLocalRules((prev) => ({
                            ...prev,
                            noShow: {
                              ...prev.noShow,
                              earliestLocalTime: e.target.value,
                            },
                          }))
                        }
                      />
                    </FormField>
                  </div>
                  <FeeEditor
                    idPrefix="pol-noshow-fee"
                    label="No-show fee"
                    fee={draftRules.noShow.fee}
                    currency={currency}
                    disabled={!canWrite}
                    errorPrefix="rules.noShow.fee"
                    fieldErrors={draftFieldErrors}
                    onValidityChange={handleNoShowValidity}
                    onChange={(fee) =>
                      updateLocalRules((prev) => ({
                        ...prev,
                        noShow: { ...prev.noShow, fee },
                      }))
                    }
                  />
                </fieldset>

                {/* 4. Invoice Numbering */}
                <fieldset className="space-y-3 rounded-lg border border-border p-4">
                  <legend className="px-1 text-sm font-semibold">
                    Invoice Numbering
                  </legend>
                  <div className="grid gap-4 sm:grid-cols-2">
                    <FormField
                      id="pol-inv-prefix"
                      label="Invoice prefix"
                      hint="Uppercase letters, digits, '-' or '/' (1–12 chars), e.g. INV- or HB-2027-"
                      error={draftFieldErrors["rules.invoice.prefix"]}
                    >
                      <Input
                        id="pol-inv-prefix"
                        disabled={!canWrite}
                        className="font-mono uppercase"
                        value={draftRules.invoice.prefix}
                        hasError={Boolean(
                          draftFieldErrors["rules.invoice.prefix"],
                        )}
                        onChange={(e) =>
                          updateLocalRules((prev) => ({
                            ...prev,
                            invoice: {
                              ...prev.invoice,
                              prefix: e.target.value.toUpperCase(),
                            },
                          }))
                        }
                      />
                    </FormField>
                    <FormField
                      id="pol-inv-digits"
                      label="Minimum sequence digits"
                      hint="1 to 12. Existing per-property sequence continues without reset."
                      error={draftFieldErrors["rules.invoice.minDigits"]}
                    >
                      <Input
                        id="pol-inv-digits"
                        type="number"
                        min={1}
                        max={12}
                        disabled={!canWrite}
                        value={String(draftRules.invoice.minDigits)}
                        hasError={Boolean(
                          draftFieldErrors["rules.invoice.minDigits"],
                        )}
                        onChange={(e) =>
                          updateLocalRules((prev) => ({
                            ...prev,
                            invoice: {
                              ...prev.invoice,
                              minDigits: Math.max(
                                1,
                                Math.min(12, Number(e.target.value) || 1),
                              ),
                            },
                          }))
                        }
                      />
                    </FormField>
                  </div>
                </fieldset>

                {canWrite && (
                  <div className="flex flex-wrap items-center justify-between gap-3">
                    <p className="text-xs text-muted-foreground">
                      Draft revision{" "}
                      <span className="font-mono font-semibold">
                        {loadedRevision}
                      </span>{" "}
                      · Last updated{" "}
                      {formatTimestamp(serverDraft.updatedAt, effectiveTimeZone)}
                    </p>
                    <div className="flex flex-wrap gap-2">
                      <Button
                        type="submit"
                        disabled={
                          saveDraftMutation.isPending ||
                          hasInvalidDraftNumericInputs
                        }
                      >
                        <Save className="h-4 w-4" aria-hidden="true" />
                        {saveDraftMutation.isPending
                          ? "Saving draft…"
                          : "Save Draft"}
                      </Button>
                    </div>
                  </div>
                )}
              </form>

              {/* Representative Booking Preview */}
              {canWrite && (
                <div className="space-y-4 rounded-lg border border-border bg-secondary/20 p-4">
                  <div className="space-y-1">
                    <h3 className="text-sm font-semibold">
                      Preview Impact on a Representative Booking
                    </h3>
                    <p className="text-xs text-muted-foreground">
                      Simulates quote totals, tax breakdown, cancellation/no-show
                      cutoffs and fees, and the next invoice number without writing
                      any booking data.
                    </p>
                  </div>

                  {previewMutation.error && (
                    <ErrorBanner error={previewMutation.error} />
                  )}

                  <form
                    className="grid gap-3 sm:grid-cols-2 lg:grid-cols-6"
                    onSubmit={(e) => {
                      e.preventDefault();
                      previewMutation.mutate({ saveFirst: isDirty });
                    }}
                  >
                    <FormField id="prev-arrival" label="Arrival" required>
                      <DateInput
                        id="prev-arrival"
                        required
                        value={previewArrival}
                        onChange={(e) => setPreviewArrival(e.target.value)}
                      />
                    </FormField>
                    <FormField id="prev-departure" label="Departure" required>
                      <DateInput
                        id="prev-departure"
                        required
                        value={previewDeparture}
                        onChange={(e) => setPreviewDeparture(e.target.value)}
                      />
                    </FormField>
                    <FormField id="prev-rooms" label="Rooms" required>
                      <Input
                        id="prev-rooms"
                        type="number"
                        min={1}
                        max={10}
                        required
                        value={previewRooms}
                        onChange={(e) => setPreviewRooms(e.target.value)}
                      />
                    </FormField>
                    <FormField id="prev-rate-src" label="Rate input">
                      <SelectInput
                        id="prev-rate-src"
                        value={previewRateSource}
                        onChange={(e) =>
                          setPreviewRateSource(
                            e.target.value as "custom" | "room_type",
                          )
                        }
                      >
                        <option value="custom">Custom nightly rate</option>
                        {roomTypes.length > 0 && (
                          <option value="room_type">Property room type</option>
                        )}
                      </SelectInput>
                    </FormField>
                    {previewRateSource === "room_type" && roomTypes.length > 0 ? (
                      <FormField id="prev-rt" label="Room type" required>
                        <SelectInput
                          id="prev-rt"
                          required
                          value={previewRoomTypeId}
                          onChange={(e) => setPreviewRoomTypeId(e.target.value)}
                        >
                          <option value="">Select…</option>
                          {roomTypes.map((rt) => (
                            <option key={rt.roomTypeId} value={rt.roomTypeId}>
                              {rt.name} ({formatMoney(rt.baseRate)})
                            </option>
                          ))}
                        </SelectInput>
                      </FormField>
                    ) : (
                      <FormField
                        id="prev-rate"
                        label={`Nightly rate (${currency})`}
                        required
                      >
                        <Input
                          id="prev-rate"
                          required
                          inputMode="decimal"
                          value={previewNightlyMajor}
                          onChange={(e) => setPreviewNightlyMajor(e.target.value)}
                        />
                      </FormField>
                    )}
                    <FormField id="prev-compare" label="Compare to">
                      <SelectInput
                        id="prev-compare"
                        value={previewCompareVersionId}
                        onChange={(e) =>
                          setPreviewCompareVersionId(e.target.value)
                        }
                      >
                        <option value="">Active for new bookings</option>
                        {comparableVersions.map((ver) => (
                          <option
                            key={ver.policyVersionId}
                            value={ver.policyVersionId}
                          >
                            {formatVersionBadge(ver.versionNo, ver.isLegacy)}
                          </option>
                        ))}
                      </SelectInput>
                    </FormField>

                    <div className="flex items-end sm:col-span-2 lg:col-span-6">
                      <Button
                        type="submit"
                        variant="secondary"
                        disabled={
                          previewMutation.isPending ||
                          (isDirty && hasInvalidDraftNumericInputs)
                        }
                      >
                        <Play className="h-3.5 w-3.5" aria-hidden="true" />
                        {previewMutation.isPending
                          ? "Running preview…"
                          : isDirty
                            ? "Save Draft & Run Preview"
                            : "Run Booking Preview"}
                      </Button>
                    </div>
                  </form>

                  {previewResult && (
                    <div
                      className="space-y-3 rounded-md border border-border bg-card p-4"
                      data-testid="policy-preview-results"
                    >
                      <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground">
                        <span>
                          Sample stay:{" "}
                          <strong className="text-foreground">
                            {formatBusinessDate(previewResult.sample.arrival)} →{" "}
                            {formatBusinessDate(previewResult.sample.departure)}
                          </strong>{" "}
                          ({previewResult.sample.nights} night
                          {previewResult.sample.nights === 1 ? "" : "s"} ×{" "}
                          {previewResult.sample.rooms} room
                          {previewResult.sample.rooms === 1 ? "" : "s"} at{" "}
                          {formatMoney(previewResult.sample.nightlyRate)}/night)
                        </span>
                      </div>

                      <div className="overflow-x-auto">
                        <Table>
                          <TableHeader>
                            <TableRow>
                              <TableHead>Metric</TableHead>
                              <TableHead>
                                Comparison (
                                {formatVersionBadge(
                                  previewResult.compareTo.versionNo,
                                  previewResult.compareTo.isLegacy,
                                )}
                                )
                              </TableHead>
                              <TableHead>Draft Policy</TableHead>
                            </TableRow>
                          </TableHeader>
                          <TableBody className="text-xs">
                            <TableRow>
                              <TableCell className="font-medium">Room Total</TableCell>
                              <TableCell>
                                {formatMoney(previewResult.compareTo.roomTotal)}
                              </TableCell>
                              <TableCell className="font-medium">
                                {formatMoney(previewResult.draft.roomTotal)}
                              </TableCell>
                            </TableRow>
                            <TableRow>
                              <TableCell className="font-medium">Tax Total</TableCell>
                              <TableCell>
                                {formatMoney(previewResult.compareTo.taxTotal)}
                              </TableCell>
                              <TableCell className="font-medium">
                                {formatMoney(previewResult.draft.taxTotal)}
                                {previewResult.draft.taxBreakdown.length > 0 && (
                                  <div className="mt-0.5 text-muted-foreground">
                                    {previewResult.draft.taxBreakdown
                                      .map(
                                        (line) =>
                                          `${formatTaxBreakdownLabel(line)}: ${formatMoney(line.tax)} on ${formatMoney(line.taxable)}`,
                                      )
                                      .join("; ")}
                                  </div>
                                )}
                              </TableCell>
                            </TableRow>
                            <TableRow>
                              <TableCell className="font-medium">Grand Total</TableCell>
                              <TableCell>
                                {formatMoney(previewResult.compareTo.grandTotal)}
                              </TableCell>
                              <TableCell className="font-semibold">
                                {formatMoney(previewResult.draft.grandTotal)}
                              </TableCell>
                            </TableRow>
                            <TableRow>
                              <TableCell className="font-medium">
                                Free Cancellation Cutoff
                              </TableCell>
                              <TableCell>
                                {previewResult.compareTo.freeCancellationUntil
                                  ? formatPropertyInstant(
                                      previewResult.compareTo.freeCancellationUntil,
                                      effectiveTimeZone,
                                    )
                                  : "None (always applies before-cutoff fee)"}
                              </TableCell>
                              <TableCell className="font-medium">
                                {previewResult.draft.freeCancellationUntil
                                  ? formatPropertyInstant(
                                      previewResult.draft.freeCancellationUntil,
                                      effectiveTimeZone,
                                    )
                                  : "None (always applies before-cutoff fee)"}
                              </TableCell>
                            </TableRow>
                            <TableRow>
                              <TableCell className="font-medium">
                                Cancellation Fee (Before / After Cutoff)
                              </TableCell>
                              <TableCell>
                                {formatMoney(
                                  previewResult.compareTo
                                    .cancellationFeeBeforeCutoff,
                                )}{" "}
                                /{" "}
                                {formatMoney(
                                  previewResult.compareTo
                                    .cancellationFeeAfterCutoff,
                                )}
                              </TableCell>
                              <TableCell className="font-medium">
                                {formatMoney(
                                  previewResult.draft.cancellationFeeBeforeCutoff,
                                )}{" "}
                                /{" "}
                                {formatMoney(
                                  previewResult.draft.cancellationFeeAfterCutoff,
                                )}
                              </TableCell>
                            </TableRow>
                            <TableRow>
                              <TableCell className="font-medium">
                                No-Show Cutoff &amp; Fee
                              </TableCell>
                              <TableCell>
                                {formatPropertyInstant(
                                  previewResult.compareTo.noShowFrom,
                                  effectiveTimeZone,
                                )}{" "}
                                · {formatMoney(previewResult.compareTo.noShowFee)}
                              </TableCell>
                              <TableCell className="font-medium">
                                {formatPropertyInstant(
                                  previewResult.draft.noShowFrom,
                                  effectiveTimeZone,
                                )}{" "}
                                · {formatMoney(previewResult.draft.noShowFee)}
                              </TableCell>
                            </TableRow>
                            <TableRow>
                              <TableCell className="font-medium">
                                Next Invoice Number
                              </TableCell>
                              <TableCell className="font-mono">
                                {previewResult.compareTo.nextInvoiceNumber}
                              </TableCell>
                              <TableCell className="font-mono font-semibold">
                                {previewResult.draft.nextInvoiceNumber}
                              </TableCell>
                            </TableRow>
                          </TableBody>
                        </Table>
                      </div>
                    </div>
                  )}
                </div>
              )}
            </div>
          ) : null}
        </CardContent>
      </Card>

      {/* Version & Publication History */}
      <Card>
        <CardHeader>
          <div className="flex items-center gap-2">
            <History className="h-4 w-4 text-muted-foreground" aria-hidden="true" />
            <CardTitle>Policy Version &amp; Publication History</CardTitle>
          </div>
          <CardDescription>
            Audited publications and activation switches for {propertyName}, newest
            first. Timestamps are stored in UTC.
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          {historyQuery.isLoading ? (
            <LoadingState label="Loading policy history…" />
          ) : historyQuery.error ? (
            <ErrorBanner
              error={historyQuery.error}
              onRetry={() => historyQuery.refetch()}
            />
          ) : historyItems.length === 0 ? (
            <EmptyState
              title="No policy publications or activation changes yet"
              description="Once a draft is published or per-property activation is toggled, the audit history will appear here."
            />
          ) : (
            <>
              <div className="overflow-x-auto">
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>Event</TableHead>
                      <TableHead>Version</TableHead>
                      <TableHead>Effective (UTC / Local)</TableHead>
                      <TableHead>Actor &amp; Reason</TableHead>
                      <TableHead>Occurred</TableHead>
                      <TableHead className="text-right">Details</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody className="text-xs">
                    {historyItems.map((item) => (
                      <TableRow key={item.eventId}>
                        <TableCell>
                          <StatusBadge status={item.action} />
                        </TableCell>
                        <TableCell className="whitespace-nowrap font-mono">
                          {item.versionNo ? `v${item.versionNo}` : "—"}
                          {item.previousVersionNo
                            ? ` (from v${item.previousVersionNo})`
                            : ""}
                        </TableCell>
                        <TableCell className="whitespace-nowrap">
                          {item.effectiveFrom
                            ? formatPropertyInstant(
                                item.effectiveFrom,
                                effectiveTimeZone,
                              )
                            : "—"}
                        </TableCell>
                        <TableCell>
                          <div className="font-medium">{item.reason}</div>
                          <div className="text-muted-foreground">
                            {item.actorEmail ?? "system"}
                            {item.signOffReference
                              ? ` · Sign-off: ${item.signOffReference}`
                              : ""}
                          </div>
                        </TableCell>
                        <TableCell className="whitespace-nowrap text-muted-foreground">
                          {formatTimestamp(item.occurredAt, effectiveTimeZone)}
                        </TableCell>
                        <TableCell className="text-right">
                          {item.policyVersionId ? (
                            <Button
                              size="sm"
                              variant="outline"
                              onClick={() =>
                                setInspectVersionId(item.policyVersionId!)
                              }
                            >
                              <Eye className="h-3.5 w-3.5" aria-hidden="true" />
                              Inspect
                            </Button>
                          ) : (
                            "—"
                          )}
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </div>
              <CursorPaginationBar
                itemCount={historyItems.length}
                hasPrevious={historyCursorStack.length > 1}
                hasNext={Boolean(nextHistoryCursor)}
                isFetching={historyQuery.isFetching}
                onPrevious={() =>
                  setHistoryCursorStack((prev) =>
                    prev.length > 1 ? prev.slice(0, -1) : prev,
                  )
                }
                onNext={() => {
                  if (nextHistoryCursor) {
                    setHistoryCursorStack((prev) => [...prev, nextHistoryCursor]);
                  }
                }}
              />
            </>
          )}
        </CardContent>
      </Card>

      {/* Publish Policy Draft Dialog */}
      <Dialog open={publishOpen} onOpenChange={setPublishOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Publish Operating Policy</DialogTitle>
            <DialogDescription>
              Published policy versions are immutable and serialized per property.
              Effective dates cannot be in the past or before an existing published
              version.
            </DialogDescription>
          </DialogHeader>

          <form
            className="space-y-4"
            onSubmit={(e) => {
              e.preventDefault();
              publishMutation.mutate();
            }}
          >
            {isDirty && (
              <div
                role="alert"
                className="rounded-md border border-amber-300 bg-amber-50 p-3 text-xs text-amber-950"
              >
                You have unsaved draft changes. Save your draft first so the
                published version matches what you see in the editor.
              </div>
            )}

            {publishMutation.error && (
              <ErrorBanner
                error={publishMutation.error}
                title={
                  isApiError(publishMutation.error) &&
                  publishMutation.error.code === "POLICY_EFFECTIVE_CONFLICT"
                    ? "Effective date conflicts with a published version"
                    : undefined
                }
              />
            )}

            {isApiError(publishMutation.error) &&
              publishMutation.error.code === "POLICY_EFFECTIVE_CONFLICT" &&
              publishMutation.error.problem.latestEffectiveFrom && (
                <p className="text-xs text-rose-800">
                  Latest published version takes effect at{" "}
                  <span className="font-mono font-semibold">
                    {publishMutation.error.problem.latestEffectiveFrom}
                  </span>{" "}
                  (
                  {formatPropertyInstant(
                    publishMutation.error.problem.latestEffectiveFrom,
                    effectiveTimeZone,
                  )}
                  ). Choose a later effective date or time.
                </p>
              )}

            <fieldset className="space-y-2">
              <legend className="text-sm font-medium">When should this policy take effect?</legend>
              <div className="space-y-2 text-sm">
                <label className="flex items-center gap-2">
                  <input
                    type="radio"
                    name="publish-effective-mode"
                    checked={effectiveMode === "date"}
                    onChange={() => setEffectiveMode("date")}
                  />
                  Property-local business date (midnight in {effectiveTimeZone})
                </label>
                <label className="flex items-center gap-2">
                  <input
                    type="radio"
                    name="publish-effective-mode"
                    checked={effectiveMode === "now"}
                    onChange={() => setEffectiveMode("now")}
                  />
                  Immediately upon publication
                </label>
                <label className="flex items-center gap-2">
                  <input
                    type="radio"
                    name="publish-effective-mode"
                    checked={effectiveMode === "instant"}
                    onChange={() => setEffectiveMode("instant")}
                  />
                  Exact UTC timestamp (RFC 3339)
                </label>
              </div>
            </fieldset>

            {effectiveMode === "date" && (
              <FormField
                id="pub-eff-date"
                label={`Effective business date (${effectiveTimeZone})`}
                required
                error={publishFieldErrors.effectiveDate}
              >
                <DateInput
                  id="pub-eff-date"
                  required
                  value={publishEffectiveDate}
                  onChange={(e) => setPublishEffectiveDate(e.target.value)}
                />
              </FormField>
            )}

            {effectiveMode === "instant" && (
              <FormField
                id="pub-eff-from"
                label="Effective UTC timestamp"
                required
                hint="Example: 2027-04-01T04:00:00Z"
                error={publishFieldErrors.effectiveFrom}
              >
                <Input
                  id="pub-eff-from"
                  required
                  className="font-mono"
                  placeholder="2027-04-01T04:00:00Z"
                  value={publishEffectiveFrom}
                  hasError={Boolean(publishFieldErrors.effectiveFrom)}
                  onChange={(e) => setPublishEffectiveFrom(e.target.value)}
                />
              </FormField>
            )}

            <FormField
              id="pub-reason"
              label="Publication reason"
              required
              error={publishFieldErrors.reason}
            >
              <Textarea
                id="pub-reason"
                required
                rows={2}
                value={publishReason}
                hasError={Boolean(publishFieldErrors.reason)}
                onChange={(e) => setPublishReason(e.target.value)}
                placeholder="Approved Q1 tax and 24-hour cancellation policy"
              />
            </FormField>

            <FormField
              id="pub-signoff"
              label="Sign-off reference (optional)"
              hint="Finance / operations approval ID from the sign-off register"
              error={publishFieldErrors.signOffReference}
            >
              <Input
                id="pub-signoff"
                value={publishSignOffRef}
                hasError={Boolean(publishFieldErrors.signOffReference)}
                onChange={(e) => setPublishSignOffRef(e.target.value)}
                placeholder="OP-SIGNOFF-2027-01"
              />
            </FormField>

            <DialogFooter>
              <Button
                variant="outline"
                onClick={() => setPublishOpen(false)}
                disabled={publishMutation.isPending}
              >
                Cancel
              </Button>
              <Button
                type="submit"
                disabled={
                  isDirty ||
                  !publishReason.trim() ||
                  (effectiveMode === "date" && !publishEffectiveDate) ||
                  (effectiveMode === "instant" && !publishEffectiveFrom.trim()) ||
                  publishMutation.isPending
                }
              >
                <CheckCircle2 className="h-4 w-4" aria-hidden="true" />
                {publishMutation.isPending ? "Publishing…" : "Publish Policy"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Discard Draft Confirmation */}
      <ConfirmDialog
        open={discardOpen}
        onOpenChange={setDiscardOpen}
        title="Discard open policy draft?"
        description="This permanently deletes the unpublished draft. Published and scheduled versions are unaffected."
        confirmLabel="Discard Draft"
        destructive
        isPending={discardDraftMutation.isPending}
        onConfirm={() => discardDraftMutation.mutate()}
      />

      {/* Activation Toggle Dialog */}
      <Dialog open={activationOpen} onOpenChange={setActivationOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>
              {activationTarget
                ? "Enable Operating Policy Activation?"
                : "Disable Operating Policy Activation?"}
            </DialogTitle>
            <DialogDescription>
              {activationTarget
                ? "New quotes, bookings, and invoices for this property will use the current published policy version. Existing bookings retain their pinned terms."
                : "New quotes, bookings, and invoices will fall back to the legacy POC baseline policy. Existing bookings retain their pinned terms."}
            </DialogDescription>
          </DialogHeader>
          <form
            className="space-y-4"
            onSubmit={(e) => {
              e.preventDefault();
              activationMutation.mutate();
            }}
          >
            {activationMutation.error && (
              <ErrorBanner error={activationMutation.error} />
            )}
            <FormField
              id="act-reason"
              label="Audit reason"
              required
              error={activationFieldErrors.reason}
            >
              <Input
                id="act-reason"
                required
                value={activationReason}
                hasError={Boolean(activationFieldErrors.reason)}
                onChange={(e) => setActivationReason(e.target.value)}
                placeholder={
                  activationTarget
                    ? "Finance & operations sign-off complete; activating v2"
                    : "Temporarily reverting new bookings to legacy baseline"
                }
              />
            </FormField>
            <DialogFooter>
              <Button
                variant="outline"
                onClick={() => setActivationOpen(false)}
                disabled={activationMutation.isPending}
              >
                Cancel
              </Button>
              <Button
                type="submit"
                variant={activationTarget ? "default" : "destructive"}
                disabled={!activationReason.trim() || activationMutation.isPending}
              >
                {activationMutation.isPending
                  ? "Updating…"
                  : activationTarget
                    ? "Enable Activation"
                    : "Disable Activation"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Version Rule Inspector Dialog */}
      <Dialog
        open={Boolean(inspectVersionId)}
        onOpenChange={(open) => !open && setInspectVersionId(null)}
      >
        <DialogContent className="max-w-2xl">
          <DialogHeader>
            <DialogTitle>
              Policy Version Details
              {inspectVersionQuery.data
                ? ` — ${formatVersionBadge(
                    inspectVersionQuery.data.versionNo,
                    inspectVersionQuery.data.isLegacy,
                  )}`
                : ""}
            </DialogTitle>
            <DialogDescription>
              Immutable policy snapshot for {propertyName} ({effectiveTimeZone}).
            </DialogDescription>
          </DialogHeader>
          {inspectVersionQuery.isLoading ? (
            <LoadingState label="Loading policy version…" />
          ) : inspectVersionQuery.error ? (
            <ErrorBanner error={inspectVersionQuery.error} />
          ) : inspectVersionQuery.data ? (
            <div className="space-y-4 text-sm">
              <div className="flex flex-wrap items-center gap-2">
                <StatusBadge status={inspectVersionQuery.data.state} />
                {inspectVersionQuery.data.isLegacy && (
                  <StatusBadge status="legacy" />
                )}
                {inspectVersionQuery.data.effectiveFrom && (
                  <span className="text-xs text-muted-foreground">
                    Effective{" "}
                    {formatPropertyInstant(
                      inspectVersionQuery.data.effectiveFrom,
                      effectiveTimeZone,
                    )}
                  </span>
                )}
              </div>
              {inspectVersionQuery.data.publishReason && (
                <p className="text-xs text-muted-foreground">
                  Reason: {inspectVersionQuery.data.publishReason}
                  {inspectVersionQuery.data.signOffReference
                    ? ` · Sign-off: ${inspectVersionQuery.data.signOffReference}`
                    : ""}
                  {inspectVersionQuery.data.publishedBy
                    ? ` · Published by ${inspectVersionQuery.data.publishedBy}`
                    : ""}
                </p>
              )}
              <RulesReadOnlySummary
                rules={inspectVersionQuery.data.rules}
                currency={currency}
                timeZone={effectiveTimeZone}
              />
              <p className="font-mono text-xs text-muted-foreground">
                Version ID: {inspectVersionQuery.data.policyVersionId}
              </p>
            </div>
          ) : null}
          <DialogFooter>
            <Button variant="outline" onClick={() => setInspectVersionId(null)}>
              Close
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
