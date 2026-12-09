import { WebhookList } from "@/components/admin/webhook-list";

/** `/admin/webhooks`: log pengiriman webhook ke semua merchant, dengan kirim ulang manual. */
export function AdminWebhooksPage() {
  return (
    <section className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold tracking-tight">Webhook</h1>
        <p className="text-sm text-muted-foreground">
          Event yang dikirim worker ke server merchant, terbaru lebih dulu.
          Event yang gagal setelah semua percobaan bisa dikirim ulang sekali
          lagi dari sini.
        </p>
      </div>
      <WebhookList />
    </section>
  );
}
