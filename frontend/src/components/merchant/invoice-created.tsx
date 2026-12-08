import { CircleCheckIcon } from "lucide-react";
import { useId } from "react";
import { Link } from "react-router";

import { CopyButton } from "@/components/copy-button";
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
import type { CreatedPayment } from "@/lib/merchant-api";
import { formatIDR } from "@/lib/money";

/**
 * Hasil buat invoice: tautan bayar untuk dibagikan ke pelanggan. `replayed`: jawaban diputar ulang
 * dari kiriman sebelumnya dengan Idempotency-Key yang sama, jadi tidak ada invoice kedua.
 */
export function InvoiceCreated({
  payment,
  replayed,
  onAgain,
}: {
  payment: CreatedPayment;
  replayed: boolean;
  onAgain: () => void;
}) {
  const linkLabelId = useId();
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <CircleCheckIcon
            aria-hidden
            className="size-5 text-emerald-700 dark:text-emerald-400"
          />
          Invoice dibuat
        </CardTitle>
        <CardDescription>
          {replayed
            ? "Ini invoice dari kiriman sebelumnya; tidak ada invoice ganda."
            : "Bagikan tautan bayar ke pelanggan."}
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-6 gap-y-2 text-sm">
          <dt className="text-muted-foreground">Nominal</dt>
          <dd className="font-semibold tabular-nums">
            {formatIDR(payment.amount)}
          </dd>
          <dt className="text-muted-foreground">Deskripsi</dt>
          <dd className="break-words">{payment.description ?? "-"}</dd>
          <dt className="text-muted-foreground">Bisa dibayar sampai</dt>
          <dd>
            <time dateTime={payment.expires_at}>
              {formatDateTime(payment.expires_at)}
            </time>
          </dd>
          <dt className="text-muted-foreground">Callback URL</dt>
          <dd className="font-mono text-xs break-all">
            {payment.callback_url}
          </dd>
        </dl>

        {payment.checkout_url ? (
          <div className="flex flex-col gap-1.5">
            <p className="text-sm font-medium" id={linkLabelId}>
              Tautan bayar
            </p>
            <div className="flex items-center gap-2">
              <code
                aria-labelledby={linkLabelId}
                className="min-w-0 flex-1 rounded-md border bg-muted px-3 py-2 font-mono text-xs break-all"
              >
                {payment.checkout_url}
              </code>
              <CopyButton value={payment.checkout_url} />
            </div>
          </div>
        ) : (
          <p className="text-sm text-muted-foreground">
            Server belum mengatur <code>PUBLIC_APP_URL</code>, jadi tautan bayar
            tidak tersedia. ID invoice: <code>{payment.payment_id}</code>
          </p>
        )}
      </CardContent>
      <CardFooter className="flex flex-wrap gap-2">
        <Button onClick={onAgain}>Buat invoice lain</Button>
        <Button asChild variant="outline">
          <Link to="/merchant">Ke dashboard</Link>
        </Button>
      </CardFooter>
    </Card>
  );
}
