"use client";

import React, { useRef, useState } from "react";
import Link from "next/link";
import { useParams } from "next/navigation";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowLeft,
  CreditCard,
  FileText,
  Plus,
  Printer,
  RotateCcw,
} from "lucide-react";
import { api, pollAsyncOperation } from "@/lib/api/client";
import { queryKeys } from "@/lib/api/query-keys";
import {
  formatBusinessDate,
  formatMinorToMajorInput,
  formatMoney,
  formatTimestamp,
  parseMajorToMinor,
  todayBusinessDate,
} from "@/lib/format";
import { createIdempotencyKey } from "@/lib/utils";
import type {
  AsyncOperationResponse,
  FolioEntryKind,
  InvoiceDetail,
  PaymentRecord,
  ReceiptDetail,
} from "@/lib/api/types";
import { useSession } from "@/lib/auth/session-context";
import { PageHeader, DateInput } from "@/components/shared/page-header";
import { FormField } from "@/components/shared/form-field";
import { StatusBadge } from "@/components/shared/status-badge";
import { TaxBreakdownList } from "@/components/customer/policy-terms-card";
import {
  EmptyState,
  ErrorBanner,
  LoadingState,
  PendingMutationBanner,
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
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";

export default function HotelFolioDetailPage() {
  const params = useParams<{ folioId: string }>();
  const folioId = params.folioId;
  const { session, activeProperty, activePropertyId } = useSession();
  const tenantId = session?.tenantId ?? null;
  const queryClient = useQueryClient();

  const [notice, setNotice] = useState<string | null>(null);
  const [pendingBanner, setPendingBanner] = useState<string | null>(null);

  // Charge dialog
  const [chargeOpen, setChargeOpen] = useState(false);
  const [chargeKind, setChargeKind] = useState<FolioEntryKind>("fee");
  const [chargeDesc, setChargeDesc] = useState("");
  const [chargeDate, setChargeDate] = useState(todayBusinessDate());
  const [chargeMajor, setChargeMajor] = useState("");

  // Payment dialog (keeps stable idempotency key per dialog submission attempt)
  const [payOpen, setPayOpen] = useState(false);
  const [payMajor, setPayMajor] = useState("");
  const [payMethod, setPayMethod] = useState<
    "cash" | "card_terminal" | "bank_transfer" | "simulated_online"
  >("card_terminal");
  const [simToken, setSimToken] = useState<
    "sim_approve" | "sim_decline" | "sim_async_approve"
  >("sim_approve");
  const [payNote, setPayNote] = useState("");
  const paymentIdempotencyKeyRef = useRef<string>(createIdempotencyKey("pay"));

  // Refund dialog
  const [refundTarget, setRefundTarget] = useState<PaymentRecord | null>(null);
  const [refundMajor, setRefundMajor] = useState("");
  const [refundReason, setRefundReason] = useState("");
  const refundIdempotencyKeyRef = useRef<string>(createIdempotencyKey("ref"));

  // Document viewer modals
  const [viewingInvoice, setViewingInvoice] = useState<InvoiceDetail | null>(null);
  const [viewingReceipt, setViewingReceipt] = useState<ReceiptDetail | null>(null);
  const [documentError, setDocumentError] = useState<unknown>(null);

  const folioQuery = useQuery({
    queryKey: activePropertyId
      ? queryKeys.property.folioDetail(tenantId, activePropertyId, folioId)
      : ["disabled"],
    queryFn: () => api.getFolio(activePropertyId!, folioId),
    enabled: Boolean(activePropertyId),
  });

  const invalidateBilling = () => {
    if (!activePropertyId) return;
    queryClient.invalidateQueries({
      queryKey: queryKeys.property.all(tenantId, activePropertyId),
    });
  };

  const chargeMutation = useMutation({
    mutationFn: () => {
      const currency =
        folioQuery.data?.balanceDue.currency ?? activeProperty?.currency ?? "USD";
      const rawMinor = parseMajorToMinor(chargeMajor, currency) ?? 0;
      const signedMinor =
        chargeKind === "room_discount" || chargeKind === "room_credit"
          ? -Math.abs(rawMinor)
          : Math.abs(rawMinor);
      return api.postFolioCharge(activePropertyId!, folioId, {
        kind: chargeKind,
        description: chargeDesc.trim(),
        businessDate: chargeDate,
        amountMinor: signedMinor,
        currency,
      });
    },
    onSuccess: (updated) => {
      queryClient.setQueryData(
        queryKeys.property.folioDetail(tenantId, activePropertyId!, folioId),
        updated,
      );
      invalidateBilling();
      setChargeOpen(false);
      setChargeDesc("");
      setChargeMajor("");
      setNotice("Immutable folio entry posted.");
    },
  });

  const paymentMutation = useMutation({
    mutationFn: async () => {
      const currency =
        folioQuery.data?.balanceDue.currency ?? activeProperty?.currency ?? "USD";
      const amountMinor = parseMajorToMinor(payMajor, currency) ?? 0;
      setPendingBanner("Submitting payment with idempotency protection…");
      const res = await api.recordPayment(
        activePropertyId!,
        folioId,
        {
          amountMinor,
          currency,
          method: payMethod,
          simulatorToken:
            payMethod === "simulated_online" ? simToken : undefined,
          note: payNote.trim() || undefined,
        },
        paymentIdempotencyKeyRef.current,
      );

      if (res.status === 202) {
        const asyncOp = res.data as AsyncOperationResponse;
        setPendingBanner(
          `Payment operation ${asyncOp.operationId} accepted — waiting for settlement confirmation…`,
        );
        const finalOp = await pollAsyncOperation(asyncOp.statusUrl);
        if (finalOp.status === "failed") {
          throw new Error(
            finalOp.error?.detail ?? "Asynchronous payment failed.",
          );
        }
      }
      return res;
    },
    onSettled: () => {
      setPendingBanner(null);
    },
    onSuccess: () => {
      paymentIdempotencyKeyRef.current = createIdempotencyKey("pay");
      setPayOpen(false);
      setPayNote("");
      setNotice("Payment confirmed and posted to folio.");
      invalidateBilling();
    },
  });

  const refundMutation = useMutation({
    mutationFn: async () => {
      const target = refundTarget!;
      const currency = target.amount.currency;
      const amountMinor = parseMajorToMinor(refundMajor, currency) ?? 0;
      setPendingBanner("Submitting refund against captured payment…");
      const res = await api.recordRefund(
        activePropertyId!,
        target.paymentId,
        {
          amountMinor,
          currency,
          reason: refundReason.trim(),
        },
        refundIdempotencyKeyRef.current,
      );
      if (res.status === 202) {
        const asyncOp = res.data as AsyncOperationResponse;
        setPendingBanner(
          `Refund operation ${asyncOp.operationId} accepted — waiting for settlement confirmation…`,
        );
        const finalOp = await pollAsyncOperation(asyncOp.statusUrl);
        if (finalOp.status === "failed") {
          throw new Error(
            finalOp.error?.detail ?? "Asynchronous refund failed.",
          );
        }
      }
      return res;
    },
    onSettled: () => {
      setPendingBanner(null);
    },
    onSuccess: () => {
      refundIdempotencyKeyRef.current = createIdempotencyKey("ref");
      setRefundTarget(null);
      setRefundMajor("");
      setRefundReason("");
      setNotice("Cash refund recorded separately from folio credits.");
      invalidateBilling();
    },
  });

  const issueInvoiceMutation = useMutation({
    mutationFn: () => api.issueInvoice(activePropertyId!, folioId),
    onSuccess: (invoice) => {
      setViewingInvoice(invoice);
      setNotice(`Sequential invoice ${invoice.invoiceNumber} issued.`);
      invalidateBilling();
    },
  });

  const openInvoice = async (invoiceId: string) => {
    setDocumentError(null);
    try {
      const inv = await api.getInvoice(activePropertyId!, invoiceId);
      setViewingInvoice(inv);
    } catch (err) {
      setDocumentError(err);
    }
  };

  const openReceipt = async (receiptId: string) => {
    setDocumentError(null);
    try {
      const rec = await api.getReceipt(activePropertyId!, receiptId);
      setViewingReceipt(rec);
    } catch (err) {
      setDocumentError(err);
    }
  };

  if (!activePropertyId) {
    return <EmptyState title="Select a property first" />;
  }

  if (folioQuery.isLoading) {
    return <LoadingState label="Loading folio ledger…" />;
  }

  if (folioQuery.error) {
    return (
      <ErrorBanner
        error={folioQuery.error}
        onRetry={() => folioQuery.refetch()}
      />
    );
  }

  const folio = folioQuery.data;
  if (!folio) {
    return <EmptyState title="Folio not found" />;
  }

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between gap-2">
        <Button asChild variant="ghost" size="sm">
          <Link href="/hotel/billing">
            <ArrowLeft className="h-4 w-4" aria-hidden="true" />
            All folios
          </Link>
        </Button>
        {folio.reservationId && (
          <Button asChild variant="outline" size="sm">
            <Link href={`/hotel/reservations/${folio.reservationId}`}>
              View Reservation
            </Link>
          </Button>
        )}
      </div>

      <PageHeader
        title={`Folio — ${folio.guestName}`}
        description={
          folio.bookingReference
            ? `Booking reference ${folio.bookingReference}`
            : `Folio ID ${folio.folioId}`
        }
        actions={
          <div className="flex flex-wrap items-center gap-2">
            <StatusBadge status={folio.status} />
            <Button
              variant="outline"
              size="sm"
              onClick={() => {
                chargeMutation.reset();
                setChargeOpen(true);
              }}
            >
              <Plus className="h-4 w-4" aria-hidden="true" />
              Post Charge / Credit
            </Button>
            <Button
              variant="outline"
              size="sm"
              disabled={issueInvoiceMutation.isPending}
              onClick={() => issueInvoiceMutation.mutate()}
            >
              <FileText className="h-4 w-4" aria-hidden="true" />
              {issueInvoiceMutation.isPending ? "Issuing…" : "Issue Invoice"}
            </Button>
            <Button
              size="sm"
              onClick={() => {
                paymentMutation.reset();
                paymentIdempotencyKeyRef.current = createIdempotencyKey("pay");
                const due = Math.max(0, folio.balanceDue.amountMinor);
                setPayMajor(
                  formatMinorToMajorInput(due, folio.balanceDue.currency),
                );
                setPayOpen(true);
              }}
            >
              <CreditCard className="h-4 w-4" aria-hidden="true" />
              Record Payment
            </Button>
          </div>
        }
      />

      {notice && <SuccessBanner message={notice} />}
      {pendingBanner && <PendingMutationBanner label={pendingBanner} />}
      {issueInvoiceMutation.error && (
        <ErrorBanner error={issueInvoiceMutation.error} />
      )}
      {documentError ? <ErrorBanner error={documentError} /> : null}

      {/* Totals */}
      <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
        <Card>
          <CardHeader className="pb-2">
            <CardDescription>Net Charges</CardDescription>
            <CardTitle className="text-xl">
              {formatMoney(folio.chargesTotal)}
            </CardTitle>
          </CardHeader>
        </Card>
        <Card>
          <CardHeader className="pb-2">
            <CardDescription>Payments Collected</CardDescription>
            <CardTitle className="text-xl text-emerald-700">
              {formatMoney(folio.paymentsTotal)}
            </CardTitle>
          </CardHeader>
        </Card>
        <Card>
          <CardHeader className="pb-2">
            <CardDescription>Cash Refunds</CardDescription>
            <CardTitle className="text-xl">
              {formatMoney(folio.refundsTotal)}
            </CardTitle>
          </CardHeader>
        </Card>
        <Card>
          <CardHeader className="pb-2">
            <CardDescription>Balance Due</CardDescription>
            <CardTitle className="text-xl">
              {formatMoney(folio.balanceDue)}
            </CardTitle>
          </CardHeader>
        </Card>
      </div>

      {/* Immutable Financial Ledger */}
      <Card>
        <CardHeader>
          <CardTitle>Charges, Discounts &amp; Credits</CardTitle>
          <CardDescription>
            Posted financial entries are immutable; adjustments appear as explicit credit entries.
          </CardDescription>
        </CardHeader>
        <CardContent>
          {folio.entries.length === 0 ? (
            <EmptyState title="No charges posted yet" />
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Business Date</TableHead>
                  <TableHead>Kind</TableHead>
                  <TableHead>Description</TableHead>
                  <TableHead className="text-right">Amount</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {folio.entries.map((entry) => (
                  <TableRow key={entry.entryId}>
                    <TableCell className="whitespace-nowrap text-xs">
                      {formatBusinessDate(entry.businessDate)}
                    </TableCell>
                    <TableCell className="capitalize text-xs">
                      {entry.kind.replace(/_/g, " ")}
                    </TableCell>
                    <TableCell>{entry.description}</TableCell>
                    <TableCell
                      className={`text-right font-medium ${
                        entry.amount.amountMinor < 0 ? "text-emerald-700" : ""
                      }`}
                    >
                      {formatMoney(entry.amount)}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>

      {/* Payments & Refunds */}
      <div className="grid gap-6 lg:grid-cols-2">
        <Card>
          <CardHeader>
            <CardTitle>Payments</CardTitle>
            <CardDescription>
              Cumulative refunds are capped at each captured payment amount.
            </CardDescription>
          </CardHeader>
          <CardContent>
            {folio.payments.length === 0 ? (
              <EmptyState title="No payments recorded" />
            ) : (
              <ul className="divide-y divide-border">
                {folio.payments.map((p) => {
                  const refundableMinor =
                    p.amount.amountMinor - p.refundedTotal.amountMinor;
                  const canRefund =
                    (p.status === "captured" ||
                      p.status === "partially_refunded") &&
                    refundableMinor > 0;
                  return (
                    <li
                      key={p.paymentId}
                      className="flex flex-wrap items-center justify-between gap-3 py-3 text-sm"
                    >
                      <div>
                        <div className="flex items-center gap-2">
                          <span className="font-semibold">
                            {formatMoney(p.amount)}
                          </span>
                          <StatusBadge status={p.status} />
                        </div>
                        <div className="text-xs text-muted-foreground capitalize">
                          {p.method.replace(/_/g, " ")} ·{" "}
                          {formatTimestamp(p.createdAt)}
                        </div>
                        {p.refundedTotal.amountMinor > 0 && (
                          <div className="text-xs text-amber-800">
                            Refunded: {formatMoney(p.refundedTotal)}
                          </div>
                        )}
                      </div>
                      <div className="flex items-center gap-2">
                        {p.receiptId && (
                          <Button
                            variant="outline"
                            size="sm"
                            onClick={() => openReceipt(p.receiptId!)}
                          >
                            Receipt
                          </Button>
                        )}
                        {canRefund && (
                          <Button
                            variant="outline"
                            size="sm"
                            onClick={() => {
                              refundMutation.reset();
                              refundIdempotencyKeyRef.current =
                                createIdempotencyKey("ref");
                              setRefundTarget(p);
                              setRefundMajor(
                                formatMinorToMajorInput(
                                  refundableMinor,
                                  p.amount.currency,
                                ),
                              );
                              setRefundReason("");
                            }}
                          >
                            <RotateCcw className="h-3.5 w-3.5" aria-hidden="true" />
                            Refund
                          </Button>
                        )}
                      </div>
                    </li>
                  );
                })}
              </ul>
            )}
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle>Issued Invoices</CardTitle>
            <CardDescription>
              Sequential per-property invoice numbers with immutable snapshots.
            </CardDescription>
          </CardHeader>
          <CardContent>
            {folio.invoices.length === 0 ? (
              <EmptyState title="No invoices issued yet" />
            ) : (
              <ul className="divide-y divide-border">
                {folio.invoices.map((inv) => (
                  <li
                    key={inv.invoiceId}
                    className="flex items-center justify-between gap-3 py-3 text-sm"
                  >
                    <div>
                      <div className="font-mono font-semibold">
                        {inv.invoiceNumber}
                      </div>
                      <div className="text-xs text-muted-foreground">
                        {formatBusinessDate(inv.businessDate)} · Total{" "}
                        {formatMoney(inv.total)} (Tax {formatMoney(inv.taxTotal)})
                      </div>
                    </div>
                    <Button
                      variant="outline"
                      size="sm"
                      onClick={() => openInvoice(inv.invoiceId)}
                    >
                      View Invoice
                    </Button>
                  </li>
                ))}
              </ul>
            )}
          </CardContent>
        </Card>
      </div>

      {/* Post Charge / Credit Dialog */}
      <Dialog open={chargeOpen} onOpenChange={setChargeOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Post Folio Charge or Credit</DialogTitle>
            <DialogDescription>
              Room credits and discounts reduce lodging revenue; fees and taxes are tracked separately.
            </DialogDescription>
          </DialogHeader>
          <form
            className="space-y-4"
            onSubmit={(e) => {
              e.preventDefault();
              chargeMutation.mutate();
            }}
          >
            {chargeMutation.error && <ErrorBanner error={chargeMutation.error} />}
            <FormField id="ch-kind" label="Entry kind" required>
              <SelectInput
                id="ch-kind"
                value={chargeKind}
                onChange={(e) => setChargeKind(e.target.value as FolioEntryKind)}
              >
                <option value="room_charge">Room Charge</option>
                <option value="room_discount">Room Discount (credit)</option>
                <option value="room_credit">Room Charge Credit (credit)</option>
                <option value="fee">Fee (e.g., resort / parking)</option>
                <option value="service_charge">Service Charge (minibar / spa)</option>
                <option value="tax">Tax</option>
              </SelectInput>
            </FormField>
            <FormField id="ch-desc" label="Description" required>
              <Input
                id="ch-desc"
                required
                value={chargeDesc}
                onChange={(e) => setChargeDesc(e.target.value)}
                placeholder="Late checkout fee / parking / goodwill credit"
              />
            </FormField>
            <div className="grid gap-3 sm:grid-cols-2">
              <FormField id="ch-date" label="Business date" required>
                <DateInput
                  id="ch-date"
                  required
                  value={chargeDate}
                  onChange={(e) => setChargeDate(e.target.value)}
                />
              </FormField>
              <FormField
                id="ch-amt"
                label={`Amount (${folio.balanceDue.currency})`}
                required
              >
                <Input
                  id="ch-amt"
                  required
                  value={chargeMajor}
                  onChange={(e) => setChargeMajor(e.target.value)}
                  placeholder="25.00"
                />
              </FormField>
            </div>
            <DialogFooter>
              <Button
                variant="outline"
                onClick={() => setChargeOpen(false)}
                disabled={chargeMutation.isPending}
              >
                Cancel
              </Button>
              <Button type="submit" disabled={chargeMutation.isPending}>
                {chargeMutation.isPending ? "Posting…" : "Post entry"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Record Payment Dialog */}
      <Dialog open={payOpen} onOpenChange={setPayOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Record Payment</DialogTitle>
            <DialogDescription>
              Protected by an Idempotency-Key so retries never post duplicate charges.
            </DialogDescription>
          </DialogHeader>
          <form
            className="space-y-4"
            onSubmit={(e) => {
              e.preventDefault();
              paymentMutation.mutate();
            }}
          >
            {paymentMutation.isPending && (
              <PendingMutationBanner label="Waiting for payment provider confirmation…" />
            )}
            {paymentMutation.error && (
              <ErrorBanner error={paymentMutation.error} />
            )}
            <div className="grid gap-3 sm:grid-cols-2">
              <FormField
                id="pay-amount"
                label={`Amount (${folio.balanceDue.currency})`}
                required
              >
                <Input
                  id="pay-amount"
                  required
                  value={payMajor}
                  onChange={(e) => setPayMajor(e.target.value)}
                />
              </FormField>
              <FormField id="pay-method" label="Payment method" required>
                <SelectInput
                  id="pay-method"
                  value={payMethod}
                  onChange={(e) =>
                    setPayMethod(
                      e.target.value as
                        | "cash"
                        | "card_terminal"
                        | "bank_transfer"
                        | "simulated_online",
                    )
                  }
                >
                  <option value="card_terminal">Card Terminal</option>
                  <option value="cash">Cash</option>
                  <option value="bank_transfer">Bank Transfer</option>
                  <option value="simulated_online">Simulated Online</option>
                </SelectInput>
              </FormField>
            </div>
            {payMethod === "simulated_online" && (
              <FormField id="pay-sim" label="Simulator outcome">
                <SelectInput
                  id="pay-sim"
                  value={simToken}
                  onChange={(e) =>
                    setSimToken(
                      e.target.value as
                        | "sim_approve"
                        | "sim_decline"
                        | "sim_async_approve",
                    )
                  }
                >
                  <option value="sim_approve">Approve immediately</option>
                  <option value="sim_async_approve">
                    Async 202 then approve
                  </option>
                  <option value="sim_decline">Decline payment</option>
                </SelectInput>
              </FormField>
            )}
            <FormField id="pay-note" label="Note (optional)">
              <Input
                id="pay-note"
                value={payNote}
                onChange={(e) => setPayNote(e.target.value)}
                placeholder="Deposit / final settlement"
              />
            </FormField>
            <DialogFooter>
              <Button
                variant="outline"
                onClick={() => setPayOpen(false)}
                disabled={paymentMutation.isPending}
              >
                Cancel
              </Button>
              <Button type="submit" disabled={paymentMutation.isPending}>
                {paymentMutation.isPending ? "Processing…" : "Submit payment"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Refund Dialog */}
      <Dialog
        open={Boolean(refundTarget)}
        onOpenChange={(open) => !open && setRefundTarget(null)}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Issue Refund</DialogTitle>
            <DialogDescription>
              Refunds are linked to the original captured payment and capped at the remaining refundable amount.
            </DialogDescription>
          </DialogHeader>
          <form
            className="space-y-4"
            onSubmit={(e) => {
              e.preventDefault();
              refundMutation.mutate();
            }}
          >
            {refundMutation.isPending && (
              <PendingMutationBanner label="Processing refund…" />
            )}
            {refundMutation.error && <ErrorBanner error={refundMutation.error} />}
            <FormField
              id="ref-amt"
              label={`Refund amount (${refundTarget?.amount.currency ?? "USD"})`}
              required
            >
              <Input
                id="ref-amt"
                required
                value={refundMajor}
                onChange={(e) => setRefundMajor(e.target.value)}
              />
            </FormField>
            <FormField id="ref-reason" label="Reason" required>
              <Input
                id="ref-reason"
                required
                value={refundReason}
                onChange={(e) => setRefundReason(e.target.value)}
                placeholder="Partial refund for early departure"
              />
            </FormField>
            <DialogFooter>
              <Button
                variant="outline"
                onClick={() => setRefundTarget(null)}
                disabled={refundMutation.isPending}
              >
                Cancel
              </Button>
              <Button
                type="submit"
                variant="destructive"
                disabled={refundMutation.isPending}
              >
                {refundMutation.isPending ? "Refunding…" : "Confirm refund"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Invoice Document Modal */}
      <Dialog
        open={Boolean(viewingInvoice)}
        onOpenChange={(open) => !open && setViewingInvoice(null)}
      >
        <DialogContent className="max-w-2xl">
          {viewingInvoice && (
            <div className="space-y-4">
              <DialogHeader>
                <DialogTitle className="font-mono">
                  Invoice {viewingInvoice.invoiceNumber}
                </DialogTitle>
                <DialogDescription>
                  {viewingInvoice.propertyName} · Issued{" "}
                  {formatTimestamp(viewingInvoice.issuedAt)}
                </DialogDescription>
              </DialogHeader>
              <div className="grid gap-2 rounded-md bg-secondary/50 p-3 text-sm sm:grid-cols-2">
                <div>
                  <span className="text-xs text-muted-foreground">Bill To</span>
                  <div className="font-medium">{viewingInvoice.guestName}</div>
                  {viewingInvoice.guestEmail && (
                    <div className="text-xs text-muted-foreground">
                      {viewingInvoice.guestEmail}
                    </div>
                  )}
                </div>
                <div className="sm:text-right">
                  <span className="text-xs text-muted-foreground">
                    Business Date
                  </span>
                  <div className="font-medium">
                    {formatBusinessDate(viewingInvoice.businessDate)}
                  </div>
                </div>
              </div>
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>Date</TableHead>
                    <TableHead>Description</TableHead>
                    <TableHead className="text-right">Total</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {viewingInvoice.lines.map((l) => (
                    <TableRow key={l.lineId}>
                      <TableCell className="text-xs">
                        {formatBusinessDate(l.businessDate)}
                      </TableCell>
                      <TableCell>{l.description}</TableCell>
                      <TableCell className="text-right">
                        {formatMoney(l.lineTotal)}
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
              <TaxBreakdownList lines={viewingInvoice.taxBreakdown} />
              <div className="space-y-1 border-t border-border pt-3 text-right text-sm">
                <div className="text-muted-foreground">
                  Tax: {formatMoney(viewingInvoice.taxTotal)}
                </div>
                <div className="text-base font-bold">
                  Invoice Total: {formatMoney(viewingInvoice.total)}
                </div>
              </div>
              {viewingInvoice.numbering && (
                <p className="font-mono text-xs text-muted-foreground">
                  Sequence #{viewingInvoice.numbering.sequence} · Prefix &ldquo;
                  {viewingInvoice.numbering.prefix}&rdquo; (min{" "}
                  {viewingInvoice.numbering.minDigits} digits)
                </p>
              )}
              {viewingInvoice.footerText && (
                <p className="text-xs text-muted-foreground">
                  {viewingInvoice.footerText}
                </p>
              )}
              <DialogFooter>
                <Button variant="outline" onClick={() => window.print()}>
                  <Printer className="h-4 w-4" aria-hidden="true" />
                  Print
                </Button>
                <Button onClick={() => setViewingInvoice(null)}>Close</Button>
              </DialogFooter>
            </div>
          )}
        </DialogContent>
      </Dialog>

      {/* Receipt Document Modal */}
      <Dialog
        open={Boolean(viewingReceipt)}
        onOpenChange={(open) => !open && setViewingReceipt(null)}
      >
        <DialogContent>
          {viewingReceipt && (
            <div className="space-y-4">
              <DialogHeader>
                <DialogTitle className="font-mono">
                  Receipt {viewingReceipt.receiptNumber}
                </DialogTitle>
                <DialogDescription>
                  {viewingReceipt.propertyName} ·{" "}
                  {formatTimestamp(viewingReceipt.issuedAt)}
                </DialogDescription>
              </DialogHeader>
              <dl className="space-y-2 rounded-md border border-border bg-secondary/30 p-4 text-sm">
                <div className="flex justify-between">
                  <dt className="text-muted-foreground">Guest</dt>
                  <dd className="font-medium">{viewingReceipt.guestName}</dd>
                </div>
                {viewingReceipt.bookingReference && (
                  <div className="flex justify-between">
                    <dt className="text-muted-foreground">Booking Ref</dt>
                    <dd className="font-mono">
                      {viewingReceipt.bookingReference}
                    </dd>
                  </div>
                )}
                <div className="flex justify-between">
                  <dt className="text-muted-foreground">Payment Method</dt>
                  <dd className="capitalize">
                    {viewingReceipt.method.replace(/_/g, " ")}
                  </dd>
                </div>
                <div className="flex justify-between border-t border-border pt-2 text-base font-bold">
                  <dt>Amount Paid</dt>
                  <dd>{formatMoney(viewingReceipt.amount)}</dd>
                </div>
              </dl>
              <DialogFooter>
                <Button variant="outline" onClick={() => window.print()}>
                  <Printer className="h-4 w-4" aria-hidden="true" />
                  Print
                </Button>
                <Button onClick={() => setViewingReceipt(null)}>Close</Button>
              </DialogFooter>
            </div>
          )}
        </DialogContent>
      </Dialog>
    </div>
  );
}
