import { useQuery } from "@tanstack/react-query";
import type { ReactNode } from "react";

import { CopyButton } from "@/components/copy-button";
import { QueryError } from "@/components/query-error";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { formatIDR } from "@/lib/money";
import { walletQuery } from "@/lib/wallet-api";

/**
 * Saldo dan nomor wallet. Saldo selalu dari server (tanpa optimistic update): dibaca ulang saat
 * tab kembali difokus dan setelah mutasi saldo (invalidate `walletKeys.all`).
 */
export function BalanceCard({ actions }: { actions?: ReactNode }) {
  const { data, error, isPending, refetch } = useQuery(walletQuery());

  if (error) {
    return (
      <QueryError
        title="Saldo gagal dimuat"
        error={error}
        onRetry={() => {
          void refetch();
        }}
      />
    );
  }

  return (
    <Card>
      <CardHeader>
        <CardDescription>Saldo</CardDescription>
        <CardTitle>
          {isPending ? (
            <Skeleton className="h-9 w-48" aria-label="Memuat saldo" />
          ) : (
            <p
              className="text-3xl font-semibold tabular-nums"
              aria-live="polite"
            >
              {formatIDR(data.balance)}
            </p>
          )}
        </CardTitle>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <div className="flex flex-col gap-1.5">
          <p className="text-sm font-medium" id="wallet-id-label">
            Nomor wallet
          </p>
          {isPending ? (
            <Skeleton className="h-9" />
          ) : (
            <div className="flex items-center gap-2">
              <code
                aria-labelledby="wallet-id-label"
                className="min-w-0 flex-1 rounded-md border bg-muted px-3 py-2 font-mono text-sm break-all"
              >
                {data.id}
              </code>
              <CopyButton value={data.id} />
            </div>
          )}
          <p className="text-xs text-muted-foreground">
            Bagikan ke pengirim supaya bisa menerima transfer, seperti nomor
            rekening.
          </p>
        </div>
        {actions}
      </CardContent>
    </Card>
  );
}
