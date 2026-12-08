import { InfoIcon } from "lucide-react";
import { Link } from "react-router";

import { FormAlert } from "@/components/form/form-alert";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { formatIDR } from "@/lib/money";
import type { Money } from "@/lib/money";
import type { Wallet } from "@/lib/wallet-api";

/**
 * Aksi untuk invoice `pending` (slot `children` `CheckoutCard`). Saldo hanya keterangan: cukup
 * atau tidak diputuskan server (`INSUFFICIENT_BALANCE`), tidak dihitung di browser.
 * `canRetry`: bayar sebelumnya belum pasti hasilnya (5xx, jaringan putus, 409); menekan Bayar
 * lagi memakai Idempotency-Key yang sama, jadi saldo tidak mungkin terpotong dua kali.
 */
export function PayPanel({
  amount,
  wallet,
  paying,
  message,
  retryIn,
  canRetry,
  needsTopup,
  onPay,
}: {
  amount: Money;
  wallet: Wallet | undefined;
  paying: boolean;
  message?: string;
  retryIn: number;
  canRetry: boolean;
  needsTopup: boolean;
  onPay: () => void;
}) {
  return (
    <div className="flex flex-col gap-3">
      {wallet !== undefined && (
        <p className="text-sm text-muted-foreground">
          Saldo kamu:{" "}
          <span className="font-medium text-foreground tabular-nums">
            {formatIDR(wallet.balance)}
          </span>
        </p>
      )}
      <FormAlert message={message} retryIn={retryIn} />
      {canRetry && retryIn === 0 && (
        <Alert>
          <InfoIcon aria-hidden />
          <AlertDescription>
            Aman dibayar ulang: invoice ini tidak akan terbayar dua kali.
          </AlertDescription>
        </Alert>
      )}
      <div className="flex flex-wrap gap-2">
        <Button onClick={onPay} disabled={paying || retryIn > 0}>
          {paying ? "Membayar..." : `Bayar ${formatIDR(amount)}`}
        </Button>
        {needsTopup && (
          <Button asChild variant="outline">
            <Link to="/user/topup">Top-up saldo</Link>
          </Button>
        )}
      </div>
    </div>
  );
}
