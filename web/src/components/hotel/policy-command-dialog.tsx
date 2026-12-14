"use client";

import React, { useEffect, useState } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import {
  AlertTriangle,
  Ban,
  CheckCircle2,
  DoorOpen,
  RefreshCw,
  ShieldAlert,
  UserX,
} from "lucide-react";
import { api } from "@/lib/api/client";
import { isApiError } from "@/lib/api/problem";
import { queryKeys } from "@/lib/api/query-keys";
import {
  formatBusinessDate,
  formatMinorToMajorInput,
  formatMoney,
  parseMajorToMinor,
} from "@/lib/format";
import {
  formatPropertyInstant,
  formatVersionBadge,
} from "@/lib/policy-format";
import type {
  PolicyCommandRequest,
  ReservationDetail,
  UUID,
} from "@/lib/api/types";
import { useSession } from "@/lib/auth/session-context";
import { FormField } from "@/components/shared/form-field";
import {
  ErrorBanner,
  LoadingState,
  PendingMutationBanner,
} from "@/components/shared/state-views";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input, Textarea } from "@/components/ui/input";

export interface PolicyCommandDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  action: "cancel" | "no_show" | null;
  propertyId: UUID;
  reservationId: UUID;
  bookingReference: string;
  onCompleted: (updated: ReservationDetail, action: "cancel" | "no_show") => void;
  onStateConflictRefresh?: () => void;
}

export function PolicyCommandDialog({
  open,
  onOpenChange,
  action,
  propertyId,
  reservationId,
  bookingReference,
  onCompleted,
  onStateConflictRefresh,
}: PolicyCommandDialogProps) {
  const { session } = useSession();
  const tenantId = session?.tenantId ?? null;

  const [reason, setReason] = useState("");
  const [useOverride, setUseOverride] = useState(false);
  const [ignoreCutoff, setIgnoreCutoff] = useState(false);
  const [waiveRetainedNight, setWaiveRetainedNight] = useState(false);
  const [overrideFeeMajor, setOverrideFeeMajor] = useState("");
  const [overrideReason, setOverrideReason] = useState("");

  const assessmentQuery = useQuery({
    queryKey: action
      ? queryKeys.property.reservationPolicyAssessment(
          tenantId,
          propertyId,
          reservationId,
          action,
        )
      : ["disabled"],
    queryFn: () =>
      api.getReservationPolicyAssessment(propertyId, reservationId, {
        action: action!,
      }),
    enabled: open && Boolean(action) && Boolean(propertyId),
    staleTime: 0,
    gcTime: 0,
  });

  const assessment = assessmentQuery.data;

  // Reset form whenever dialog opens or action changes
  useEffect(() => {
    if (open) {
      setReason("");
      setUseOverride(false);
      setIgnoreCutoff(false);
      setWaiveRetainedNight(false);
      setOverrideFeeMajor("");
      setOverrideReason("");
    }
  }, [open, action]);

  // Note: overrideFeeMajor stays empty by default so cutoff-only overrides
  // (e.g. early no-show) keep the full policy fee unless staff explicitly
  // enters a reduced amount or clicks "Waive fee (0)".

  const submitMutation = useMutation({
    mutationFn: async () => {
      if (!action || !assessment) {
        throw new Error("Policy assessment has not loaded yet");
      }

      const isCancelCutoffOverride =
        action === "cancel" && useOverride && ignoreCutoff;

      const payload: PolicyCommandRequest = {
        reason: reason.trim(),
        // When ignoring a cancellation cutoff, the backend re-evaluates the
        // before-cutoff fee before checking expectedFeeMinor, so sending the
        // after-cutoff assessment amount would always trigger 409 POLICY_FEE_CHANGED.
        ...(isCancelCutoffOverride
          ? {}
          : { expectedFeeMinor: assessment.fee.amount.amountMinor }),
      };

      if (useOverride) {
        let feeAmountMinor: number | undefined;
        if (assessment.override.feeReducible && !isCancelCutoffOverride) {
          if (assessment.fee.method === "retained_nights") {
            if (waiveRetainedNight) {
              feeAmountMinor = 0;
            }
          } else if (overrideFeeMajor.trim() !== "") {
            const parsed = parseMajorToMinor(
              overrideFeeMajor,
              assessment.fee.amount.currency,
            );
            if (parsed !== null) {
              feeAmountMinor = parsed;
            }
          }
        }

        payload.override = {
          reason: overrideReason.trim(),
          ...(ignoreCutoff ? { ignoreCutoff: true } : {}),
          ...(feeAmountMinor !== undefined ? { feeAmountMinor } : {}),
        };
      }

      if (action === "cancel") {
        return api.cancelReservation(propertyId, reservationId, payload);
      }
      return api.markNoShowReservation(propertyId, reservationId, payload);
    },
    onSuccess: (updated) => {
      if (action) {
        onCompleted(updated, action);
      }
      onOpenChange(false);
    },
  });

  // Reset mutation error when reopening or changing action
  useEffect(() => {
    if (open) {
      submitMutation.reset();
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, action]);

  const submitApiError = isApiError(submitMutation.error)
    ? submitMutation.error
    : null;
  const fieldErrors = submitApiError ? submitApiError.fieldErrors : {};
  const isFeeChangedConflict = submitApiError?.code === "POLICY_FEE_CHANGED";
  const currentFeeMinorFromError =
    isFeeChangedConflict &&
    typeof submitApiError?.problem.currentFeeMinor === "number"
      ? submitApiError.problem.currentFeeMinor
      : null;

  const isCancel = action === "cancel";
  const isCancelCutoffOverride = isCancel && useOverride && ignoreCutoff;

  // Validate client-side override fee bounds when applicable
  let overrideFeeError: string | undefined =
    fieldErrors["override.feeAmountMinor"];
  let parsedOverrideFeeMinor: number | undefined;
  if (
    assessment &&
    useOverride &&
    !isCancelCutoffOverride &&
    assessment.override.feeReducible &&
    assessment.fee.method !== "retained_nights" &&
    overrideFeeMajor.trim() !== ""
  ) {
    const parsed = parseMajorToMinor(
      overrideFeeMajor,
      assessment.fee.amount.currency,
    );
    if (parsed === null || parsed < 0) {
      overrideFeeError = "Enter a valid non-negative amount.";
    } else if (parsed > assessment.fee.amount.amountMinor) {
      overrideFeeError = `Cannot exceed the policy fee of ${formatMoney(assessment.fee.amount)}.`;
    } else {
      parsedOverrideFeeMinor = parsed;
    }
  }

  const hasSelectedOverrideEffect =
    !useOverride ||
    ignoreCutoff ||
    (assessment?.fee.method === "retained_nights"
      ? waiveRetainedNight
      : parsedOverrideFeeMinor !== undefined);

  const canProceedWithAction = Boolean(
    assessment &&
      (assessment.allowed ||
        (useOverride &&
          assessment.override.permitted &&
          assessment.override.cutoffOverridable &&
          ignoreCutoff)),
  );

  const canSubmit =
    Boolean(assessment) &&
    canProceedWithAction &&
    Boolean(reason.trim()) &&
    (!useOverride || (Boolean(overrideReason.trim()) && hasSelectedOverrideEffect)) &&
    !overrideFeeError &&
    !submitMutation.isPending;

  const canShowOverrideControls = Boolean(
    assessment &&
      assessment.override.permitted &&
      (assessment.override.cutoffOverridable ||
        assessment.override.feeReducible),
  );

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[90vh] max-w-xl overflow-y-auto">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            {isCancel ? (
              <Ban className="h-5 w-5 text-rose-700" aria-hidden="true" />
            ) : (
              <UserX className="h-5 w-5 text-rose-700" aria-hidden="true" />
            )}
            {isCancel
              ? `Cancel Reservation ${bookingReference}`
              : `Mark No-Show — ${bookingReference}`}
          </DialogTitle>
          <DialogDescription>
            Review the pinned operating policy cutoff, estimated fee, and room
            release consequences before confirming.
          </DialogDescription>
        </DialogHeader>

        {assessmentQuery.isLoading ? (
          <LoadingState label="Evaluating pinned policy cutoff and fees…" />
        ) : assessmentQuery.error ? (
          <ErrorBanner
            error={assessmentQuery.error}
            title="Could not evaluate reservation policy"
            onRetry={() => assessmentQuery.refetch()}
          />
        ) : assessment ? (
          <form
            className="space-y-4"
            onSubmit={(e) => {
              e.preventDefault();
              if (canSubmit) {
                submitMutation.mutate();
              }
            }}
          >
            {/* Pinned Policy Header */}
            <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-border bg-secondary/30 px-3 py-2 text-xs">
              <div className="flex flex-wrap items-center gap-2">
                <span className="font-semibold text-foreground">
                  Pinned Policy:
                </span>
                <Badge variant="outline" className="font-mono">
                  {formatVersionBadge(assessment.versionNo, assessment.isLegacy)}
                </Badge>
                <Badge variant="secondary">{assessment.timeZone}</Badge>
              </div>
              <Button
                type="button"
                variant="ghost"
                size="sm"
                className="h-7 px-2 text-xs"
                onClick={() => {
                  submitMutation.reset();
                  assessmentQuery.refetch();
                }}
                disabled={assessmentQuery.isFetching}
              >
                <RefreshCw className="h-3 w-3" aria-hidden="true" />
                Refresh
              </Button>
            </div>

            {/* Blocked State Alert */}
            {!assessment.allowed && assessment.blockedBy && (
              <div
                role="alert"
                data-testid="policy-assessment-blocked"
                className="flex items-start gap-2.5 rounded-lg border border-rose-200 bg-rose-50 p-3.5 text-sm text-rose-900"
              >
                <ShieldAlert
                  className="mt-0.5 h-4 w-4 shrink-0 text-rose-700"
                  aria-hidden="true"
                />
                <div className="space-y-1">
                  <p className="font-semibold">Action currently blocked by policy</p>
                  <p>{assessment.blockedBy.detail}</p>
                  <p className="font-mono text-xs text-rose-700">
                    Code: {assessment.blockedBy.code}
                  </p>
                  {assessment.override.permitted &&
                    assessment.override.cutoffOverridable && (
                      <p className="text-xs font-medium text-rose-950">
                        You hold override permission — enable the cutoff override
                        below and provide an audit reason to proceed.
                      </p>
                    )}
                </div>
              </div>
            )}

            {/* Cutoff, Fee & Financial Summary */}
            <dl
              className="grid gap-3 rounded-lg border border-border bg-card p-4 text-sm sm:grid-cols-2"
              data-testid="policy-assessment-summary"
            >
              <div>
                <dt className="text-xs text-muted-foreground">
                  {isCancel ? "Cancellation Cutoff" : "Earliest No-Show Time"}
                </dt>
                <dd className="mt-0.5 font-medium">
                  {assessment.cutoffAt
                    ? formatPropertyInstant(
                        assessment.cutoffAt,
                        assessment.timeZone,
                      )
                    : "No cutoff configured"}
                </dd>
                {assessment.beforeCutoff !== null && (
                  <dd className="mt-1">
                    <Badge
                      variant={
                        isCancel
                          ? assessment.beforeCutoff
                            ? "success"
                            : "warning"
                          : assessment.beforeCutoff
                            ? "warning"
                            : "info"
                      }
                    >
                      {assessment.beforeCutoff
                        ? "Before cutoff"
                        : "At or past cutoff"}
                    </Badge>
                  </dd>
                )}
              </div>

              <div>
                <dt className="text-xs text-muted-foreground">Estimated Fee</dt>
                <dd className="mt-0.5 text-base font-bold">
                  {formatMoney(assessment.fee.amount)}
                </dd>
                <dd className="text-xs text-muted-foreground">
                  {assessment.fee.method === "retained_nights"
                    ? "Retains arrival night room & tax"
                    : assessment.fee.method === "fee_charge"
                      ? `Posts one ${assessment.fee.kind.replace(/_/g, " ")} fee entry`
                      : "No fee posted"}
                </dd>
              </div>

              <div>
                <dt className="text-xs text-muted-foreground">
                  Estimated Room/Tax Credits
                </dt>
                <dd className="mt-0.5 font-medium text-emerald-700">
                  {formatMoney(assessment.estimatedCredits)}
                </dd>
              </div>

              <div>
                <dt className="text-xs text-muted-foreground">
                  Estimated Folio Balance After
                </dt>
                <dd className="mt-0.5 font-semibold">
                  {formatMoney(assessment.estimatedBalanceAfter)}
                </dd>
                {assessment.estimatedBalanceAfter.amountMinor < 0 && (
                  <dd className="mt-0.5 text-xs text-amber-800">
                    Credit balance (e.g. deposit): issue any refund separately
                    from Billing.
                  </dd>
                )}
              </div>
            </dl>

            {/* Room Release Consequence */}
            <div
              className="space-y-2 rounded-lg border border-border bg-secondary/20 p-3.5 text-xs"
              data-testid="policy-rooms-released"
            >
              <div className="flex items-center gap-1.5 font-semibold text-foreground">
                <DoorOpen className="h-4 w-4 text-primary" aria-hidden="true" />
                <span>Room Inventory Consequence</span>
              </div>
              {assessment.roomsReleased.length === 0 ? (
                <p className="text-muted-foreground">
                  No future room allocations will be released.
                </p>
              ) : (
                <>
                  <p className="text-muted-foreground">
                    The following room allocation
                    {assessment.roomsReleased.length === 1 ? "" : "s"} will
                    return to sellable inventory immediately:
                  </p>
                  <ul className="space-y-1">
                    {assessment.roomsReleased.map((room) => (
                      <li
                        key={`${room.roomId}-${room.startDate}`}
                        className="flex flex-wrap items-center justify-between gap-2 rounded bg-card px-2.5 py-1.5"
                      >
                        <span className="font-semibold">
                          Room #{room.roomNumber}
                        </span>
                        <span className="font-mono text-muted-foreground">
                          {formatBusinessDate(room.startDate)} →{" "}
                          {formatBusinessDate(room.endDate)}
                        </span>
                      </li>
                    ))}
                  </ul>
                </>
              )}
            </div>

            {/* Policy Fee Changed Conflict Alert */}
            {isFeeChangedConflict && (
              <div
                role="alert"
                data-testid="policy-fee-changed-alert"
                className="flex flex-col gap-3 rounded-lg border border-amber-300 bg-amber-50 p-3.5 text-sm text-amber-950 sm:flex-row sm:items-start sm:justify-between"
              >
                <div className="flex items-start gap-2">
                  <AlertTriangle
                    className="mt-0.5 h-4 w-4 shrink-0 text-amber-700"
                    aria-hidden="true"
                  />
                  <div className="space-y-1">
                    <p className="font-semibold">
                      Policy fee changed since this dialog opened
                    </p>
                    <p>
                      {submitMutation.error instanceof Error
                        ? submitMutation.error.message
                        : "Review the updated fee before confirming."}
                      {currentFeeMinorFromError !== null && (
                        <>
                          {" "}
                          Updated fee:{" "}
                          <strong>
                            {formatMoney({
                              amountMinor: currentFeeMinorFromError,
                              currency: assessment.fee.amount.currency,
                            })}
                          </strong>
                          .
                        </>
                      )}
                    </p>
                  </div>
                </div>
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  onClick={() => {
                    submitMutation.reset();
                    assessmentQuery.refetch();
                  }}
                >
                  <RefreshCw className="h-3.5 w-3.5" aria-hidden="true" />
                  Refresh assessment
                </Button>
              </div>
            )}

            {/* Other API errors */}
            {submitMutation.error && !isFeeChangedConflict && (
              <ErrorBanner
                error={submitMutation.error}
                onRetry={
                  isApiError(submitMutation.error) &&
                  submitMutation.error.requiresStateRefresh
                    ? () => {
                        submitMutation.reset();
                        assessmentQuery.refetch();
                        onStateConflictRefresh?.();
                      }
                    : undefined
                }
              />
            )}

            {submitMutation.isPending && (
              <PendingMutationBanner
                label={
                  isCancel
                    ? "Cancelling reservation and releasing rooms…"
                    : "Recording no-show and releasing rooms…"
                }
              />
            )}

            {/* Permitted Policy Overrides */}
            {canShowOverrideControls ? (
              <div
                className="space-y-3 rounded-lg border border-border bg-secondary/20 p-3.5"
                data-testid="policy-override-section"
              >
                <label className="flex items-center gap-2 text-sm font-semibold">
                  <input
                    id="pol-ovr-toggle"
                    type="checkbox"
                    className="h-4 w-4 accent-primary"
                    checked={useOverride}
                    onChange={(e) => setUseOverride(e.target.checked)}
                  />
                  Apply permitted policy override (audited)
                </label>

                {useOverride && (
                  <div className="space-y-3 pl-6">
                    {assessment.override.cutoffOverridable && (
                      <label className="flex items-center gap-2 text-sm">
                        <input
                          id="pol-ovr-cutoff"
                          type="checkbox"
                          className="h-4 w-4 accent-primary"
                          checked={ignoreCutoff}
                          onChange={(e) => setIgnoreCutoff(e.target.checked)}
                        />
                        {isCancel
                          ? "Ignore cutoff (apply before-cutoff cancellation fee)"
                          : "Override no-show cutoff (record no-show early on arrival day)"}
                      </label>
                    )}

                    {assessment.override.feeReducible &&
                      (isCancelCutoffOverride ? (
                        <p className="text-xs text-muted-foreground">
                          Ignoring the cancellation cutoff applies the policy&apos;s
                          before-cutoff cancellation fee automatically.
                        </p>
                      ) : assessment.fee.method === "retained_nights" ? (
                        <label className="flex items-center gap-2 text-sm">
                          <input
                            id="pol-ovr-waive-night"
                            type="checkbox"
                            className="h-4 w-4 accent-primary"
                            checked={waiveRetainedNight}
                            onChange={(e) =>
                              setWaiveRetainedNight(e.target.checked)
                            }
                          />
                          Waive retained first-night charge (credit all nights)
                        </label>
                      ) : (
                        <div className="space-y-2">
                          <div className="flex flex-wrap items-end gap-2">
                            <FormField
                              id="pol-ovr-fee"
                              label={`Override fee (${assessment.fee.amount.currency})`}
                              hint={`Leave blank to keep ${formatMoney(assessment.fee.amount)}, or enter 0 to ${formatMoney(assessment.fee.amount)}`}
                              error={overrideFeeError}
                              className="flex-1"
                            >
                              <Input
                                id="pol-ovr-fee"
                                inputMode="decimal"
                                value={overrideFeeMajor}
                                placeholder="Leave blank to keep policy fee"
                                hasError={Boolean(overrideFeeError)}
                                onChange={(e) =>
                                  setOverrideFeeMajor(e.target.value)
                                }
                              />
                            </FormField>
                            <Button
                              type="button"
                              variant="outline"
                              size="sm"
                              onClick={() =>
                                setOverrideFeeMajor(
                                  formatMinorToMajorInput(
                                    0,
                                    assessment.fee.amount.currency,
                                  ),
                                )
                              }
                            >
                              Waive fee (0)
                            </Button>
                          </div>
                        </div>
                      ))}

                    <FormField
                      id="pol-ovr-reason"
                      label="Override reason"
                      required
                      hint="Required for every policy override; recorded in the reservation audit log."
                      error={fieldErrors["override.reason"]}
                    >
                      <Textarea
                        id="pol-ovr-reason"
                        required
                        rows={2}
                        value={overrideReason}
                        hasError={Boolean(fieldErrors["override.reason"])}
                        onChange={(e) => setOverrideReason(e.target.value)}
                        placeholder="e.g. Guest flight cancelled due to weather — manager approved fee waiver"
                      />
                    </FormField>

                    {!hasSelectedOverrideEffect && (
                      <p className="text-xs text-amber-800">
                        Select a cutoff override or fee reduction/waiver above, or
                        uncheck &ldquo;Apply permitted policy override&rdquo;.
                      </p>
                    )}
                  </div>
                )}
              </div>
            ) : (
              !assessment.override.permitted && (
                <p className="text-xs text-muted-foreground">
                  Policy overrides (waiving or reducing fees or overriding
                  cutoffs) require the{" "}
                  <span className="font-mono">reservations.policy_override</span>{" "}
                  permission.
                </p>
              )
            )}

            {/* Required Audit Reason */}
            <FormField
              id="pol-cmd-reason"
              label={isCancel ? "Cancellation reason" : "No-show reason"}
              required
              error={fieldErrors.reason}
            >
              <Input
                id="pol-cmd-reason"
                required
                value={reason}
                hasError={Boolean(fieldErrors.reason)}
                onChange={(e) => setReason(e.target.value)}
                placeholder={
                  isCancel
                    ? "Guest requested cancellation by phone"
                    : "Guest did not arrive after property no-show cutoff"
                }
              />
            </FormField>

            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                onClick={() => onOpenChange(false)}
                disabled={submitMutation.isPending}
              >
                Close
              </Button>
              <Button
                type="submit"
                variant="destructive"
                disabled={!canSubmit}
              >
                <CheckCircle2 className="h-4 w-4" aria-hidden="true" />
                {submitMutation.isPending
                  ? "Working…"
                  : isCancel
                    ? "Confirm Cancellation"
                    : "Confirm No-Show"}
              </Button>
            </DialogFooter>
          </form>
        ) : null}
      </DialogContent>
    </Dialog>
  );
}
