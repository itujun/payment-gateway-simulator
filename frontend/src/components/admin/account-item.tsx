import { Link } from "react-router";

import { AccountStatusAction } from "@/components/admin/account-status-action";
import { Badge } from "@/components/ui/badge";
import { ownerTransactionsPath } from "@/lib/admin-api";
import type { AdminAccount, LedgerOwner } from "@/lib/admin-api";
import { formatDateTime } from "@/lib/datetime";
import { formatIDR } from "@/lib/money";
import type { Role } from "@/lib/session";

// `Record`: tsc menolak bila backend menambah role dan di sini lupa diberi nama.
const roleLabel: Record<Role, string> = {
  user: "User",
  merchant: "Merchant",
  admin: "Admin",
};

/** Saldo pemilik akun: wallet untuk user, saldo merchant untuk merchant, tidak ada untuk admin. */
function Holding({ account }: { account: AdminAccount }) {
  if (account.wallet) {
    return (
      <p className="text-xs text-muted-foreground">
        Wallet <code className="font-mono">{account.wallet.id}</code> · saldo{" "}
        <span className="font-medium text-foreground tabular-nums">
          {formatIDR(account.wallet.balance)}
        </span>
      </p>
    );
  }
  if (account.merchant) {
    return (
      <p className="text-xs text-muted-foreground">
        {account.merchant.business_name} · saldo{" "}
        <span className="font-medium text-foreground tabular-nums">
          {formatIDR(account.merchant.balance)}
        </span>
      </p>
    );
  }
  return null;
}

/** Pemilik ledger akun ini: wallet untuk user, merchant untuk merchant, tidak ada untuk admin. */
function ledgerOwner(account: AdminAccount): LedgerOwner | null {
  if (account.wallet) return { kind: "wallet", id: account.wallet.id };
  if (account.merchant) return { kind: "merchant", id: account.merchant.id };
  return null;
}

export function AccountItem({ account }: { account: AdminAccount }) {
  const owner = ledgerOwner(account);
  return (
    <li
      aria-label={`Akun ${account.email}`}
      className="flex flex-col gap-3 py-3 sm:flex-row sm:items-start"
    >
      <div className="min-w-0 flex-1">
        <p className="flex flex-wrap items-center gap-2 text-sm font-medium">
          <span className="break-all">{account.email}</span>
          <Badge variant="secondary">{roleLabel[account.role]}</Badge>
          {account.is_active ? (
            <Badge
              variant="outline"
              className="border-emerald-600/30 text-emerald-700 dark:text-emerald-400"
            >
              Aktif
            </Badge>
          ) : (
            <Badge variant="outline" className="text-destructive">
              Nonaktif
            </Badge>
          )}
        </p>
        <Holding account={account} />
        <p className="text-xs text-muted-foreground">
          Terdaftar{" "}
          <time dateTime={account.created_at}>
            {formatDateTime(account.created_at)}
          </time>
        </p>
        {owner && (
          <Link
            to={ownerTransactionsPath(owner)}
            className="text-xs font-medium underline-offset-4 hover:underline"
          >
            Lihat transaksi
          </Link>
        )}
      </div>
      <AccountStatusAction account={account} />
    </li>
  );
}
