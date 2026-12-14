import React from "react";
import { Badge, type BadgeProps } from "@/components/ui/badge";

const STATUS_MAP: Record<string, { label: string; variant: BadgeProps["variant"] }> = {
  // Reservation statuses
  hold: { label: "Hold", variant: "warning" },
  confirmed: { label: "Confirmed", variant: "info" },
  checked_in: { label: "Checked In", variant: "success" },
  checked_out: { label: "Checked Out", variant: "secondary" },
  cancelled: { label: "Cancelled", variant: "danger" },
  no_show: { label: "No-Show", variant: "danger" },

  // Payment statuses
  unpaid: { label: "Unpaid", variant: "warning" },
  pending: { label: "Pending", variant: "warning" },
  processing: { label: "Processing", variant: "warning" },
  authorized: { label: "Authorized", variant: "info" },
  partially_paid: { label: "Partially Paid", variant: "info" },
  paid: { label: "Paid", variant: "success" },
  captured: { label: "Captured", variant: "success" },
  succeeded: { label: "Succeeded", variant: "success" },
  partially_refunded: { label: "Partially Refunded", variant: "warning" },
  refunded: { label: "Refunded", variant: "secondary" },
  failed: { label: "Failed", variant: "danger" },

  // Room operational statuses
  available: { label: "Available", variant: "success" },
  cleaning: { label: "Cleaning", variant: "warning" },
  maintenance: { label: "Maintenance", variant: "danger" },
  out_of_service: { label: "Out of Service", variant: "danger" },

  // Tenant / Staff / Folio / Invoice statuses
  active: { label: "Active", variant: "success" },
  onboarding: { label: "Onboarding", variant: "info" },
  invited: { label: "Invited", variant: "info" },
  suspended: { label: "Suspended", variant: "danger" },
  disabled: { label: "Disabled", variant: "secondary" },
  open: { label: "Open", variant: "warning" },
  settled: { label: "Settled", variant: "success" },
  closed: { label: "Closed", variant: "secondary" },
  issued: { label: "Issued", variant: "success" },
  voided: { label: "Voided", variant: "danger" },

  // Stock movement types
  receipt: { label: "Receipt", variant: "success" },
  consumption: { label: "Consumption", variant: "info" },
  transfer: { label: "Transfer", variant: "secondary" },
  adjustment: { label: "Adjustment", variant: "warning" },

  // Policy versions & history
  draft: { label: "Draft", variant: "warning" },
  current: { label: "Current", variant: "success" },
  scheduled: { label: "Scheduled", variant: "info" },
  superseded: { label: "Superseded", variant: "secondary" },
  published: { label: "Published", variant: "success" },
  legacy: { label: "Legacy Baseline", variant: "secondary" },
  activation_enabled: { label: "Activation Enabled", variant: "success" },
  activation_disabled: { label: "Activation Disabled", variant: "warning" },

  // Report calculation status
  approved_baseline: { label: "Approved Baseline", variant: "success" },
  preview_pending_signoff: { label: "Preview (Pending Sign-off)", variant: "warning" },
};

export function StatusBadge({
  status,
  className,
}: {
  status: string;
  className?: string;
}) {
  const entry = STATUS_MAP[status] ?? {
    label: status.replace(/_/g, " "),
    variant: "outline" as const,
  };
  return (
    <Badge variant={entry.variant} className={className}>
      {entry.label}
    </Badge>
  );
}
