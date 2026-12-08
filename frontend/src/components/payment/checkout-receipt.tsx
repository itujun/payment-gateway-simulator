import { CircleCheckIcon } from "lucide-react";
import { Link } from "react-router";

import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { formatDateTime } from "@/lib/datetime";
import { formatIDR } from "@/lib/money";
import type { CheckoutResult } from "@/lib/payment-api";

/**
 * Struk bayar invoice. `replayed`: jawaban diputar ulang dari kiriman sebelumnya dengan
 * Idempotency-Key yang sama, jadi saldo TIDAK dipotong lagi.
 */
export function CheckoutReceipt({
  receipt,
  merchantName,
  replayed,
}: {
  receipt: CheckoutResult;
  merchantName: string;
  replayed: boolean;
}) {
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <CircleCheckIcon
            aria-hidden
            className="size-5 text-emerald-700 dark:text-emerald-400"
          />
          Pembayaran berhasil
        </CardTitle>
        <CardDescription>
          {replayed
            ? "Ini hasil pembayaran sebelumnya; saldo tidak dipotong dua kali."
            : "Saldo terpotong dan merchant sudah menerima pembayaranmu."}
        </CardDescription>
      </CardHeader>
      <CardContent>
        <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-6 gap-y-2 text-sm">
          <dt className="text-muted-foreground">Merchant</dt>
          <dd className="font-medium break-words">{merchantName}</dd>
          <dt className="text-muted-foreground">Nominal</dt>
          <dd className="font-semibold tabular-nums">
            {formatIDR(receipt.amount)}
          </dd>
          <dt className="text-muted-foreground">Saldo kamu sekarang</dt>
          <dd className="tabular-nums">{formatIDR(receipt.balance_after)}</dd>
          <dt className="text-muted-foreground">Waktu</dt>
          <dd>
            <time dateTime={receipt.paid_at}>
              {formatDateTime(receipt.paid_at)}
            </time>
          </dd>
          <dt className="text-muted-foreground">Referensi</dt>
          <dd>
            <code className="text-xs break-all">{receipt.reference_id}</code>
          </dd>
        </dl>
      </CardContent>
      <CardFooter>
        <Button asChild>
          <Link to="/user">Kembali ke dashboard</Link>
        </Button>
      </CardFooter>
    </Card>
  );
}
