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
import type { Transfer } from "@/lib/wallet-api";

/**
 * Struk transfer. `replayed`: jawaban diputar ulang dari kiriman sebelumnya dengan
 * Idempotency-Key yang sama, jadi uang TIDAK dikirim lagi.
 */
export function TransferReceipt({
  receipt,
  replayed,
  onAgain,
}: {
  receipt: Transfer;
  replayed: boolean;
  onAgain: () => void;
}) {
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <CircleCheckIcon
            aria-hidden
            className="size-5 text-emerald-700 dark:text-emerald-400"
          />
          Transfer berhasil
        </CardTitle>
        <CardDescription>
          {replayed
            ? "Ini hasil kiriman sebelumnya; uang tidak dikirim dua kali."
            : "Uang sudah masuk ke wallet tujuan."}
        </CardDescription>
      </CardHeader>
      <CardContent>
        <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-6 gap-y-2 text-sm">
          <dt className="text-muted-foreground">Nominal</dt>
          <dd className="font-semibold tabular-nums">
            {formatIDR(receipt.amount)}
          </dd>
          <dt className="text-muted-foreground">Ke wallet</dt>
          <dd>
            <code className="font-mono text-xs break-all">
              {receipt.to_wallet_id}
            </code>
          </dd>
          <dt className="text-muted-foreground">Saldo kamu sekarang</dt>
          <dd className="tabular-nums">{formatIDR(receipt.balance_after)}</dd>
          <dt className="text-muted-foreground">Waktu</dt>
          <dd>
            <time dateTime={receipt.created_at}>
              {formatDateTime(receipt.created_at)}
            </time>
          </dd>
          <dt className="text-muted-foreground">Referensi</dt>
          <dd>
            <code className="text-xs break-all">{receipt.reference_id}</code>
          </dd>
        </dl>
      </CardContent>
      <CardFooter className="flex flex-wrap gap-2">
        <Button asChild>
          <Link to="/user">Kembali ke dashboard</Link>
        </Button>
        <Button variant="outline" onClick={onAgain}>
          Transfer lagi
        </Button>
      </CardFooter>
    </Card>
  );
}
