import { CopyButton } from "@/components/copy-button";
import { RefundAction } from "@/components/merchant/refund-action";
import { Badge } from "@/components/ui/badge";
import { formatDateTime } from "@/lib/datetime";
import type {
  MerchantPayment,
  PaymentStatus,
  WebhookEventType,
  WebhookStatus,
  WebhookSummary,
} from "@/lib/merchant-api";
import { formatIDR } from "@/lib/money";
import { cn } from "@/lib/utils";

// `Record` membuat tsc menolak bila backend menambah status dan di sini lupa diberi nama.
const statusView: Record<PaymentStatus, { label: string; tone: string }> = {
  pending: { label: "Menunggu bayar", tone: "" },
  paid: {
    label: "Dibayar",
    tone: "border-emerald-600/30 text-emerald-700 dark:text-emerald-400",
  },
  expired: { label: "Kedaluwarsa", tone: "text-muted-foreground" },
  refunded: {
    label: "Direfund",
    tone: "border-amber-600/30 text-amber-700 dark:text-amber-400",
  },
};

const eventLabel: Record<WebhookEventType, string> = {
  "payment.succeeded": "pembayaran",
  "refund.succeeded": "refund",
  "refund.failed": "refund gagal",
};

const webhookView: Record<WebhookStatus, { label: string; tone: string }> = {
  pending: { label: "antre", tone: "text-muted-foreground" },
  retrying: {
    label: "dicoba ulang",
    tone: "text-amber-700 dark:text-amber-400",
  },
  delivered: {
    label: "terkirim",
    tone: "text-emerald-700 dark:text-emerald-400",
  },
  failed: { label: "gagal", tone: "text-destructive" },
};

/** Satu kalimat keadaan webhook terbaru, mis. "Webhook pembayaran: dicoba ulang (3×)". */
function WebhookLine({ webhook }: { webhook: WebhookSummary }) {
  const view = webhookView[webhook.status];
  return (
    <p className="text-xs text-muted-foreground">
      Webhook {eventLabel[webhook.event_type]}:{" "}
      <span className={cn("font-medium", view.tone)}>{view.label}</span>
      {webhook.attempt_count > 0 && ` (${webhook.attempt_count}× dicoba)`}
    </p>
  );
}

/** Waktu yang paling berguna menurut status: kapan dibayar, atau sampai kapan bisa dibayar. */
function timeLine(p: MerchantPayment): { label: string; iso: string } {
  if (p.paid_at) return { label: "Dibayar pada", iso: p.paid_at };
  if (p.status === "pending")
    return { label: "Bisa dibayar sampai", iso: p.expires_at };
  if (p.status === "expired")
    return { label: "Berakhir pada", iso: p.expires_at };
  return { label: "Dibuat pada", iso: p.created_at };
}

export function PaymentItem({ payment }: { payment: MerchantPayment }) {
  const status = statusView[payment.status];
  const time = timeLine(payment);
  // Tautan bayar hanya berguna selama invoice masih bisa dibayar.
  const shareLink = payment.status === "pending" ? payment.checkout_url : null;

  return (
    <li
      aria-label={`Invoice ${payment.payment_id}`}
      className="flex flex-col gap-2 py-3"
    >
      <div className="flex items-start gap-3">
        <div className="min-w-0 flex-1">
          <p className="flex flex-wrap items-center gap-2 text-sm font-medium">
            <span
              className={cn(
                !payment.description && "text-muted-foreground italic",
              )}
            >
              {payment.description ?? "Tanpa deskripsi"}
            </span>
            <Badge variant="outline" className={status.tone}>
              {status.label}
            </Badge>
          </p>
          <p className="text-xs text-muted-foreground">
            {time.label}{" "}
            <time dateTime={time.iso}>{formatDateTime(time.iso)}</time>
          </p>
          {payment.latest_webhook && (
            <WebhookLine webhook={payment.latest_webhook} />
          )}
        </div>
        <p className="text-sm font-semibold whitespace-nowrap tabular-nums">
          {formatIDR(payment.amount)}
        </p>
      </div>
      {shareLink && (
        <div className="flex items-center gap-2">
          <code className="min-w-0 flex-1 truncate rounded-md border bg-muted px-3 py-2 font-mono text-xs">
            {shareLink}
          </code>
          <CopyButton value={shareLink} />
        </div>
      )}
      <RefundAction payment={payment} />
    </li>
  );
}
