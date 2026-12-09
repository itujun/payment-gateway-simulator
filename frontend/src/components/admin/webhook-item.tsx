import { WebhookRetryAction } from "@/components/admin/webhook-retry-action";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import type { AdminWebhook } from "@/lib/admin-api";
import { formatDateTime } from "@/lib/datetime";
import { webhookEventLabel, webhookStatusLabel } from "@/lib/merchant-api";
import type { WebhookStatus } from "@/lib/merchant-api";

const statusTone: Record<WebhookStatus, string> = {
  pending: "",
  retrying: "border-amber-600/30 text-amber-700 dark:text-amber-400",
  delivered: "border-emerald-600/30 text-emerald-700 dark:text-emerald-400",
  failed: "text-destructive",
};

function When({ label, iso }: { label: string; iso: string | null }) {
  if (!iso) return null;
  return (
    <p className="text-xs text-muted-foreground">
      {label} <time dateTime={iso}>{formatDateTime(iso)}</time>
    </p>
  );
}

/**
 * Satu event webhook dengan jejak pengirimannya. Nama merchant bisa diklik untuk menyaring daftar
 * ke merchant itu (`onMerchant`).
 */
export function WebhookItem({
  webhook,
  onMerchant,
}: {
  webhook: AdminWebhook;
  onMerchant: (merchantId: string) => void;
}) {
  const label = webhookStatusLabel[webhook.status];

  return (
    <li
      aria-label={`Webhook ${webhook.id}`}
      className="flex flex-col gap-3 py-3 sm:flex-row sm:items-start"
    >
      <div className="min-w-0 flex-1">
        <p className="flex flex-wrap items-center gap-2 text-sm font-medium">
          Event {webhookEventLabel[webhook.event_type]}
          <Badge variant="outline" className={statusTone[webhook.status]}>
            {label.charAt(0).toUpperCase() + label.slice(1)}
          </Badge>
        </p>
        <Button
          variant="link"
          size="sm"
          className="h-auto p-0 text-xs"
          aria-label={`Hanya webhook ${webhook.merchant_name}`}
          onClick={() => {
            onMerchant(webhook.merchant_id);
          }}
        >
          {webhook.merchant_name}
        </Button>
        <p className="font-mono text-xs break-all text-muted-foreground">
          {webhook.target_url}
        </p>
        <p className="text-xs text-muted-foreground">
          {webhook.attempt_count === 0
            ? "Belum pernah dicoba"
            : `${webhook.attempt_count}× dicoba`}
          {webhook.response_status_code !== null &&
            ` · jawaban terakhir HTTP ${webhook.response_status_code}`}
        </p>
        {webhook.last_error && (
          <p className="text-xs break-words text-destructive">
            Error terakhir: {webhook.last_error}
          </p>
        )}
        <When label="Terkirim" iso={webhook.delivered_at} />
        <When label="Percobaan berikutnya" iso={webhook.next_retry_at} />
        <When label="Terakhir dicoba" iso={webhook.last_attempted_at} />
        <When label="Dibuat" iso={webhook.created_at} />
        <p className="text-xs text-muted-foreground">
          Invoice <code className="font-mono">{webhook.payment_id}</code>
        </p>
      </div>
      <WebhookRetryAction webhook={webhook} />
    </li>
  );
}
