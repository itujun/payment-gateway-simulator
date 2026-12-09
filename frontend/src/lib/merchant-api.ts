import { infiniteQueryOptions, queryOptions } from "@tanstack/react-query";

import { api, idempotentPost } from "@/lib/api-client";
import type { CursorPage, IdempotentResult } from "@/lib/api-client";
import type { InvoiceValues, RefundValues } from "@/lib/merchant-schema";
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

/** Nama jenis event webhook, dipakai dashboard merchant dan panel admin. */
export const webhookEventLabel: Record<WebhookEventType, string> = {
  "payment.succeeded": "pembayaran",
  "refund.succeeded": "refund",
  "refund.failed": "refund gagal",
};

/** Nama status pengiriman webhook, dipakai dashboard merchant dan panel admin. */
export const webhookStatusLabel: Record<WebhookStatus, string> = {
  pending: "antre",
  retrying: "dicoba ulang",
  delivered: "terkirim",
  failed: "gagal",
};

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

/** Baris per halaman daftar merchant (backend menerima 1–100, bawaan 20). */
export const MERCHANT_PAGE_SIZE = 20;

/** Satu baris `GET /api/v1/merchant/refunds`. Refund selalu penuh: `amount` = nominal invoice. */
export interface MerchantRefund {
  refund_id: string;
  payment_id: string;
  merchant_id: string;
  amount: Money;
  currency: "IDR";
  /** `failed` = dicoba dan dikirim sebagai webhook `refund.failed`, tetapi uang tidak berpindah. */
  status: "succeeded" | "failed";
  /** null untuk refund `succeeded`. */
  failure_code: RefundFailureCode | null;
  /** null bila merchant tidak mengisi alasan. */
  reason: string | null;
  reference_id: string;
  processed_at: string;
  /** Deskripsi invoice yang di-refund; null bila invoice dibuat tanpa deskripsi. */
  payment_description: string | null;
}

export type RefundFailureCode =
  "insufficient_merchant_balance" | "wallet_balance_limit";

/** Kalimat untuk refund gagal, dipakai riwayat refund dan hasil tombol Refund. */
export const refundFailureLabel: Record<RefundFailureCode, string> = {
  insufficient_merchant_balance: "Saldo merchant tidak cukup",
  wallet_balance_limit: "Saldo wallet pembeli akan melewati batas",
};

/**
 * Semua key data merchant diawali `merchantKeys.all`. Setelah membuat invoice (T3.8) atau refund
 * (T3.9), panggil `invalidateQueries({ queryKey: merchantKeys.all })`: saldo dan daftar dibaca
 * ulang dari server.
 */
export const merchantKeys = {
  all: ["merchant"] as const,
  profile: () => [...merchantKeys.all, "profile"] as const,
  payments: () => [...merchantKeys.all, "payments"] as const,
  refunds: () => [...merchantKeys.all, "refunds"] as const,
};

/** `path?limit=20` untuk halaman pertama, `&cursor=...` untuk halaman berikutnya. */
function pagePath(path: string, cursor: string | undefined): string {
  const params = new URLSearchParams({ limit: String(MERCHANT_PAGE_SIZE) });
  if (cursor) params.set("cursor", cursor);
  return `${path}?${params}`;
}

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
    queryFn: ({ pageParam, signal }) =>
      api<CursorPage<MerchantPayment>>(
        pagePath("/merchant/payments", pageParam),
        { signal },
      ),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (page) => page.next_cursor ?? undefined,
  });

/** Riwayat refund per halaman (keyset), terbaru lebih dulu, termasuk refund yang gagal. */
export const merchantRefundsQuery = () =>
  infiniteQueryOptions({
    queryKey: merchantKeys.refunds(),
    queryFn: ({ pageParam, signal }) =>
      api<CursorPage<MerchantRefund>>(
        pagePath("/merchant/refunds", pageParam),
        { signal },
      ),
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

/** `POST /api/v1/merchant/api-key/rotate`. `api_key` hanya ada di jawaban ini. */
export interface RotatedAPIKey {
  api_key: string;
  api_key_prefix: string;
}

/**
 * Buat API key baru; key lama langsung ditolak Payment API. Tanpa Idempotency-Key dan tidak
 * pernah di-retry otomatis: kiriman ulang akan merotasi sekali lagi dan mematikan key yang baru.
 */
export function rotateAPIKey(): Promise<RotatedAPIKey> {
  return api<RotatedAPIKey>("/merchant/api-key/rotate", { method: "POST" });
}

/** `POST /api/v1/merchant/payments`: invoice yang baru dibuat (selalu `pending`). */
export interface CreatedPayment {
  payment_id: string;
  merchant_id: string;
  amount: Money;
  currency: "IDR";
  description: string | null;
  /** Tujuan webhook invoice ini: dari form, atau callback bawaan merchant. */
  callback_url: string;
  status: "pending";
  expires_at: string;
  created_at: string;
  /** Halaman bayar untuk pelanggan; null bila `PUBLIC_APP_URL` server kosong. */
  checkout_url: string | null;
}

/**
 * Buat invoice dari dashboard (pintu JWT; pintu API key `POST /payments` berbagi catatan
 * Idempotency yang sama). Field opsional yang kosong tidak dikirim, jadi isi form yang sama selalu
 * menghasilkan body yang sama, dan kiriman ulang dengan key yang sama diputar ulang backend.
 */
export function createPayment(
  values: InvoiceValues,
  idempotencyKey: string,
): Promise<IdempotentResult<CreatedPayment>> {
  return idempotentPost(
    "/merchant/payments",
    {
      amount: values.amount,
      ...(values.description !== "" && { description: values.description }),
      ...(values.callback_url !== "" && { callback_url: values.callback_url }),
      expires_in: Number(values.expires_in),
    },
    idempotencyKey,
  );
}

/** `POST /api/v1/merchant/payments/{id}/refund`: refund yang tercatat, berhasil atau gagal. */
export type CreatedRefund = Omit<MerchantRefund, "payment_description">;

/**
 * Refund penuh invoice dari dashboard. Jawaban 201 juga untuk refund `failed` (uang tidak
 * berpindah, invoice tetap `paid`). Body selalu `{"reason": ...}`, juga saat alasan kosong: tanpa
 * body dan `{}` punya sidik jari Idempotency berbeda, jadi bentuknya dibuat tetap.
 */
export function refundPayment(
  paymentID: string,
  values: RefundValues,
  idempotencyKey: string,
): Promise<IdempotentResult<CreatedRefund>> {
  return idempotentPost(
    `/merchant/payments/${encodeURIComponent(paymentID)}/refund`,
    { reason: values.reason },
    idempotencyKey,
  );
}
