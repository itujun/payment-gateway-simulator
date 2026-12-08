import { ArrowDownLeftIcon, ArrowUpRightIcon } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { formatDateTime } from "@/lib/datetime";
import { formatIDR, formatSignedIDR } from "@/lib/money";
import { cn } from "@/lib/utils";
import type {
  WalletTransaction,
  WalletTransactionType,
} from "@/lib/wallet-api";

/** Nama jenis untuk user. `Record` membuat tsc menolak bila ada jenis yang lupa diberi nama. */
const transactionLabel: Record<WalletTransactionType, string> = {
  topup: "Top-up via Midtrans",
  topup_simulated: "Top-up",
  transfer_in: "Transfer masuk",
  transfer_out: "Transfer keluar",
  payment_out: "Pembayaran ke merchant",
  refund_in: "Refund dari merchant",
};

export function TransactionItem({ tx }: { tx: WalletTransaction }) {
  // Arah dari backend (`direction`), bukan dihitung ulang dari jenis di sini.
  const credit = tx.direction === "credit";
  const Icon = credit ? ArrowDownLeftIcon : ArrowUpRightIcon;

  return (
    <li className="flex items-center gap-3 py-3">
      <span
        aria-hidden
        className={cn(
          "flex size-9 shrink-0 items-center justify-center rounded-full",
          credit
            ? "bg-emerald-500/10 text-emerald-700 dark:text-emerald-400"
            : "bg-muted text-foreground",
        )}
      >
        <Icon className="size-4" />
      </span>
      <div className="min-w-0 flex-1">
        <p className="flex flex-wrap items-center gap-2 text-sm font-medium">
          {transactionLabel[tx.type]}
          {tx.type === "topup_simulated" && (
            <Badge variant="outline">Simulasi</Badge>
          )}
        </p>
        <p className="text-xs text-muted-foreground">
          <time dateTime={tx.created_at}>{formatDateTime(tx.created_at)}</time>
        </p>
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
