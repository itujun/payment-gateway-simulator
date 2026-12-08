import { queryOptions } from "@tanstack/react-query";

import { api } from "@/lib/api-client";
import type { Money } from "@/lib/money";

/** `GET /api/v1/wallet`. `id` adalah nomor wallet yang dibagikan untuk menerima transfer. */
export interface Wallet {
  id: string;
  balance: Money;
  currency: "IDR";
}

/**
 * Semua key data wallet diawali `walletKeys.all`. Setelah mutasi saldo (top-up T3.4, transfer
 * T3.5), panggil `invalidateQueries({ queryKey: walletKeys.all })`: saldo selalu dibaca ulang
 * dari server, tidak pernah dihitung sendiri di browser.
 */
export const walletKeys = {
  all: ["wallet"] as const,
  balance: () => [...walletKeys.all, "balance"] as const,
};

export const walletQuery = () =>
  queryOptions({
    queryKey: walletKeys.balance(),
    queryFn: ({ signal }) => api<Wallet>("/wallet", { signal }),
  });
