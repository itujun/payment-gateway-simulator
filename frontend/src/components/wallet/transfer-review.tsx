import { InfoIcon } from "lucide-react";

import { FormAlert } from "@/components/form/form-alert";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { formatIDR } from "@/lib/money";
import type { TransferValues } from "@/lib/transfer-schema";

/**
 * Langkah 2: ringkasan sebelum uang dikirim. Transfer tidak bisa dibatalkan, dan backend tidak
 * memberi nama pemilik wallet (anti-enumerasi), jadi user memeriksa nomor wallet di sini.
 * `canResend`: kiriman sebelumnya belum pasti hasilnya (5xx, jaringan putus, 409); menekan Kirim
 * lagi memakai Idempotency-Key yang sama, jadi tidak mungkin terkirim dua kali.
 */
export function TransferReview({
  values,
  sending,
  serverMessage,
  retryIn,
  canResend,
  onEdit,
  onSend,
}: {
  values: TransferValues;
  sending: boolean;
  serverMessage?: string;
  retryIn: number;
  canResend: boolean;
  onEdit: () => void;
  onSend: () => void;
}) {
  return (
    <Card>
      <CardHeader>
        <CardTitle>Periksa sebelum mengirim</CardTitle>
        <CardDescription>
          Transfer tidak bisa dibatalkan setelah dikirim.
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-6 gap-y-2 text-sm">
          <dt className="text-muted-foreground">Ke wallet</dt>
          <dd>
            <code className="font-mono break-all">{values.to_wallet_id}</code>
          </dd>
          <dt className="text-muted-foreground">Nominal</dt>
          <dd className="text-lg font-semibold tabular-nums">
            {formatIDR(values.amount)}
          </dd>
        </dl>
        <FormAlert message={serverMessage} retryIn={retryIn} />
        {canResend && retryIn === 0 && (
          <Alert>
            <InfoIcon aria-hidden />
            <AlertDescription>
              Aman dikirim ulang: transfer yang sama tidak akan diproses dua
              kali.
            </AlertDescription>
          </Alert>
        )}
      </CardContent>
      <CardFooter className="flex flex-wrap gap-2">
        <Button variant="outline" onClick={onEdit} disabled={sending}>
          Ubah
        </Button>
        <Button onClick={onSend} disabled={sending || retryIn > 0}>
          {sending ? "Mengirim..." : `Kirim ${formatIDR(values.amount)}`}
        </Button>
      </CardFooter>
    </Card>
  );
}
