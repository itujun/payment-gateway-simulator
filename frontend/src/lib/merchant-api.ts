import { infiniteQueryOptions, queryOptions } from "@tanstack/react-query";

import { api } from "@/lib/api-client";
import type { CursorPage } from "@/lib/api-client";
import type { Money } from "@/lib/money";

/**
 * `GET /api/v1/merchant/profile`. `balance` adalah saldo merchant (hasil pembayaran dikurangi
 * refund). API key asli tidak pernah dikirim lagi setelah dibuat; yang ada hanya prefix-nya.
 */
export interface MerchantProfile {
  merchant_id: string;
  business_name: string;
  /** null sampai merchant mengatur callback default (T3.7b). */
  callback_url: string | null;
  api_key_prefix: string;
  balance: Money;
  currency: "IDR";
  created_at: string;
  updated_at: string;
}

export type PaymentStatus = "pending" | "paid" | "expired" | "refunded";
export type WebhookEventType =
  "payment.succeeded" | "refund.succeeded" | "refund.failed";
export type WebhookStatus = "pending" | "retrying" | "delivered" | "failed";

/** Keadaan pengiriman event webhook TERBARU sebuah invoice ke server merchant. */
export interface WebhookSummary {
  event_type: WebhookEventType;
  status: WebhookStatus;
  /** Jumlah percobaan kirim sejauh ini; 0 = belum pernah dicoba. */
  attempt_count: number;
}

/**
 * Satu baris `GET /api/v1/merchant/payments`. `status` sudah efektif: `pending` yang lewat
 * `expires_at` dikirim `expired` walau scanner belum menandainya.
 */
export interface MerchantPayment {
  payment_id: string;
  amount: Money;
  currency: "IDR";
  description: string | null;
  callback_url: string;
  status: PaymentStatus;
  expires_at: string;
  /** null sampai invoice dibayar. */
  paid_at: string | null;
  created_at: string;
  /** Alamat halaman bayar untuk pelanggan; null bila `PUBLIC_APP_URL` server kosong. */
  checkout_url: string | null;
  /** null bila invoice belum pernah memicu webhook (belum dibayar). */
  latest_webhook: WebhookSummary | null;
}

/** Invoice per halaman (backend menerima 1–100, bawaan 20). */
export const PAYMENTS_PAGE_SIZE = 20;

/**
 * Semua key data merchant diawali `merchantKeys.all`. Setelah membuat invoice (T3.8) atau refund
 * (T3.9), panggil `invalidateQueries({ queryKey: merchantKeys.all })`: saldo dan daftar dibaca
 * ulang dari server.
 */
export const merchantKeys = {
  all: ["merchant"] as const,
  profile: () => [...merchantKeys.all, "profile"] as const,
  payments: () => [...merchantKeys.all, "payments"] as const,
};

export const merchantProfileQuery = () =>
  queryOptions({
    queryKey: merchantKeys.profile(),
    queryFn: ({ signal }) =>
      api<MerchantProfile>("/merchant/profile", { signal }),
  });

/** Daftar invoice per halaman (keyset), terbaru lebih dulu; berhenti saat `next_cursor` null. */
export const merchantPaymentsQuery = () =>
  infiniteQueryOptions({
    queryKey: merchantKeys.payments(),
    queryFn: ({ pageParam, signal }) => {
      const params = new URLSearchParams({ limit: String(PAYMENTS_PAGE_SIZE) });
      if (pageParam) params.set("cursor", pageParam);
      return api<CursorPage<MerchantPayment>>(`/merchant/payments?${params}`, {
        signal,
      });
    },
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (page) => page.next_cursor ?? undefined,
  });

/**
 * `PATCH /api/v1/merchant/callback-url`: ubah callback default. Jawabannya profil lengkap yang
 * sudah tersimpan, jadi pemanggil cukup menaruhnya di cache (`setQueryData`) tanpa request ulang.
 * Invoice lama tidak ikut berubah: setiap invoice menyimpan callback URL-nya sendiri saat dibuat.
 */
export function updateCallbackURL(
  callbackURL: string,
): Promise<MerchantProfile> {
  return api<MerchantProfile>("/merchant/callback-url", {
    method: "PATCH",
    body: { callback_url: callbackURL },
  });
}

/**
 * `GET /api/v1/merchant/webhook-secret`: kunci HMAC-SHA256 untuk memeriksa header
 * `PayWaySim-Signature`. Sengaja bukan `queryOptions`: secret hanya diminta saat tombol diklik,
 * tidak disimpan di cache TanStack Query, dan tidak dibaca ulang saat tab difokus (jatahnya
 * `merchant-settings-user`, 30 per jam).
 */
export function fetchWebhookSecret(): Promise<{ webhook_secret: string }> {
  return api<{ webhook_secret: string }>("/merchant/webhook-secret");
}
