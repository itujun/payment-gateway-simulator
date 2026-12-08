import { FlaskConicalIcon, PlusIcon, SendIcon } from "lucide-react";
import { Link } from "react-router";

import { Button } from "@/components/ui/button";
import { BalanceCard } from "@/components/wallet/balance-card";
import { TransactionHistory } from "@/components/wallet/transaction-history";
import { useFeature } from "@/lib/config-api";

export function UserDashboardPage() {
  return (
    <section className="flex flex-col gap-6">
      <h1 className="text-2xl font-semibold tracking-tight">Dashboard User</h1>
      <div className="grid gap-8 lg:grid-cols-[minmax(0,24rem)_minmax(0,1fr)] lg:items-start">
        <BalanceCard actions={<WalletActions />} />
        <TransactionHistory />
      </div>
    </section>
  );
}

/**
 * Top-up dua jalur (Midtrans sebagai jalur utama, simulasi sebagai cadangan demo) dan transfer.
 * Tombol top-up hanya tampil bila `GET /config` memastikan route-nya terpasang.
 */
function WalletActions() {
  const midtrans = useFeature("midtrans_topup");
  const simulated = useFeature("simulated_topup");
  return (
    <div className="flex flex-wrap gap-2">
      {midtrans && (
        <Button asChild className="flex-1">
          <Link to="/user/topup">
            <PlusIcon aria-hidden />
            Top-up Saldo
          </Link>
        </Button>
      )}
      {simulated && (
        <Button asChild variant="outline" className="flex-1">
          <Link to="/user/topup?via=simulated">
            <FlaskConicalIcon aria-hidden />
            Top-up Simulasi
          </Link>
        </Button>
      )}
      <Button asChild variant="secondary" className="flex-1">
        <Link to="/user/transfer">
          <SendIcon aria-hidden />
          Transfer
        </Link>
      </Button>
    </div>
  );
}
