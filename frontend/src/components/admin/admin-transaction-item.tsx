import { ArrowDownLeftIcon, ArrowUpRightIcon } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import type {
  AdminTransaction,
  LedgerOwner,
  LedgerType,
} from "@/lib/admin-api";
import { formatDateTime } from "@/lib/datetime";
import { formatIDR, formatSignedIDR } from "@/lib/money";
import { cn } from "@/lib/utils";

/**
 * Nama jenis dari sudut pandang pemilik baris. `Record`: tsc menolak bila backend menambah jenis
 * dan di sini lupa diberi nama.
 */
const ledgerLabel: Record<LedgerType, string> = {
  topup: "Top-up Midtrans",
  topup_simulated: "Top-up simulasi",
  transfer_in: "Transfer masuk",
  transfer_out: "Transfer keluar",
  payment_in: "Pembayaran diterima",
  payment_out: "Pembayaran invoice",
  refund_in: "Refund diterima",
  refund_out: "Refund dikirim",
};

/**
 * Satu baris ledger seluruh platform. Email pemilik bisa diklik untuk menyaring daftar ke pemilik
 * itu saja (`onOwner`).
 */
export function AdminTransactionItem({
  tx,
  onOwner,
}: {
  tx: AdminTransaction;
  onOwner: (owner: LedgerOwner) => void;
}) {
  const credit = tx.direction === "credit";
  const Icon = credit ? ArrowDownLeftIcon : ArrowUpRightIcon;

  return (
    <li
      aria-label={`Transaksi ${tx.id}`}
      className="flex items-start gap-3 py-3"
    >
      <span
        aria-hidden
        className={cn(
          "mt-0.5 flex size-9 shrink-0 items-center justify-center rounded-full",
          credit
            ? "bg-emerald-500/10 text-emerald-700 dark:text-emerald-400"
            : "bg-muted text-foreground",
        )}
      >
        <Icon className="size-4" />
      </span>
      <div className="min-w-0 flex-1">
        <p className="flex flex-wrap items-center gap-2 text-sm font-medium">
          {ledgerLabel[tx.type]}
          <Badge variant="secondary">
            {tx.owner.kind === "wallet" ? "Wallet" : "Merchant"}
          </Badge>
        </p>
        <Button
          variant="link"
          size="sm"
          className="h-auto p-0 text-xs break-all whitespace-normal"
          aria-label={`Hanya transaksi ${tx.owner.email}`}
          onClick={() => {
            onOwner({ kind: tx.owner.kind, id: tx.owner.id });
          }}
        >
          {tx.owner.email}
        </Button>
        <p className="text-xs text-muted-foreground">
          <time dateTime={tx.created_at}>{formatDateTime(tx.created_at)}</time>
        </p>
        {tx.payment_id && (
          <p className="text-xs text-muted-foreground">
            Invoice <code className="font-mono">{tx.payment_id}</code>
          </p>
        )}
      </div>
      <div className="text-right">
        <p
          className={cn(
            "text-sm font-semibold whitespace-nowrap tabular-nums",
            credit && "text-emerald-700 dark:text-emerald-400",
          )}
        >
          {formatSignedIDR(tx.amount, tx.direction)}
        </p>
        <p className="text-xs whitespace-nowrap text-muted-foreground tabular-nums">
          Saldo {formatIDR(tx.balance_after)}
        </p>
      </div>
    </li>
  );
}
