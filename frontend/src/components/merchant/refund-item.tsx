import { Badge } from "@/components/ui/badge";
import { formatDateTime } from "@/lib/datetime";
import type { MerchantRefund, RefundFailureCode } from "@/lib/merchant-api";
import { formatSignedIDR } from "@/lib/money";
import { cn } from "@/lib/utils";

const failureLabel: Record<RefundFailureCode, string> = {
  insufficient_merchant_balance: "Saldo merchant tidak cukup",
  wallet_balance_limit: "Saldo wallet pembeli akan melewati batas",
};

/**
 * Satu refund. Refund berhasil mengurangi saldo merchant (tanda minus); refund gagal tidak
 * memindahkan uang, jadi nominalnya dicoret.
 */
export function RefundItem({ refund }: { refund: MerchantRefund }) {
  const failed = refund.status === "failed";

  return (
    <li
      aria-label={`Refund ${refund.refund_id}`}
      className="flex items-start gap-3 py-3"
    >
      <div className="min-w-0 flex-1">
        <p className="flex flex-wrap items-center gap-2 text-sm font-medium">
          <span
            className={cn(
              !refund.payment_description && "text-muted-foreground italic",
            )}
          >
            {refund.payment_description ?? "Tanpa deskripsi"}
          </span>
          <Badge
            variant="outline"
            className={
              failed
                ? "text-destructive"
                : "border-emerald-600/30 text-emerald-700 dark:text-emerald-400"
            }
          >
            {failed ? "Gagal" : "Berhasil"}
          </Badge>
        </p>
        {failed && refund.failure_code && (
          <p className="text-xs text-destructive">
            {failureLabel[refund.failure_code]}
          </p>
        )}
        {refund.reason && (
          <p className="text-xs break-words text-muted-foreground">
            Alasan: {refund.reason}
          </p>
        )}
        <p className="text-xs text-muted-foreground">
          <time dateTime={refund.processed_at}>
            {formatDateTime(refund.processed_at)}
          </time>
        </p>
      </div>
      <p
        className={cn(
          "text-sm font-semibold whitespace-nowrap tabular-nums",
          failed && "text-muted-foreground line-through",
        )}
      >
        {formatSignedIDR(refund.amount, "debit")}
      </p>
    </li>
  );
}
