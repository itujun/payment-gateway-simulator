import { useQuery } from "@tanstack/react-query";

import { CallbackUrlForm } from "@/components/merchant/callback-url-form";
import { WebhookSecret } from "@/components/merchant/webhook-secret";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import { merchantProfileQuery } from "@/lib/merchant-api";

/**
 * Pengaturan webhook: ke mana PayWaySim mengirim event (callback URL) dan kunci untuk memeriksa
 * tanda tangannya (webhook secret). Profil dibaca dari query yang sama dengan kartu saldo, jadi
 * tidak ada request tambahan; error profil sudah ditampilkan kartu saldo.
 */
export function WebhookSettings() {
  const { data, isPending, isError } = useQuery(merchantProfileQuery());
  if (isError) return null;

  return (
    <Card>
      <CardHeader>
        <CardTitle>Webhook</CardTitle>
        <CardDescription>
          PayWaySim mengirim event pembayaran dan refund ke server kamu.
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-6">
        {isPending ? (
          <Skeleton className="h-24" aria-label="Memuat pengaturan webhook" />
        ) : (
          <CallbackUrlForm current={data.callback_url} />
        )}
        <Separator />
        <WebhookSecret />
      </CardContent>
    </Card>
  );
}
