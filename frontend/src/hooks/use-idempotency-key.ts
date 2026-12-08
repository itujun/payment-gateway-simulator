import { useCallback, useRef } from "react";

import { ErrorCode, isApiError } from "@/lib/api-error";

/**
 * `true` bila hasil request sudah pasti dan akan sama bila diulang dengan key yang sama: semua
 * 4xx kecuali 429 (belum diproses) dan `409 IDEMPOTENCY_IN_PROGRESS` (request pertama masih
 * berjalan). Backend menyimpan dan memutar ulang 422 untuk key yang sama, jadi setelah user
 * memperbaiki keadaannya, percobaan berikutnya harus memakai key baru.
 * 5xx dan jaringan putus: belum pasti uangnya sudah berpindah atau belum, jadi key WAJIB
 * dipertahankan; retry dengan key sama tidak akan memproses dua kali.
 */
export function isFinalOutcome(err: unknown): boolean {
  return (
    isApiError(err) &&
    err.status >= 400 &&
    err.status < 500 &&
    err.status !== 429 &&
    !isApiError(err, ErrorCode.IdempotencyInProgress)
  );
}

/**
 * Satu Idempotency-Key per niat user. `keyFor(payload)` mengembalikan key yang sama selama isi
 * request sama (retry setelah 409, 429, 503, atau jaringan putus) dan key baru begitu isinya
 * berubah, karena key lama dengan isi berbeda ditolak backend (`422 IDEMPOTENCY_KEY_REUSED`).
 * - `reset()` setelah sukses: kiriman berikutnya, walau isinya sama, adalah niat baru.
 * - `settle(err)` setelah gagal: key dibuang hanya bila hasilnya sudah pasti (`isFinalOutcome`).
 */
export function useIdempotencyKey() {
  const current = useRef<{ payload: string; key: string } | null>(null);

  const keyFor = useCallback((payload: unknown): string => {
    const serialized = JSON.stringify(payload);
    if (current.current?.payload !== serialized) {
      current.current = { payload: serialized, key: crypto.randomUUID() };
    }
    return current.current.key;
  }, []);

  const reset = useCallback(() => {
    current.current = null;
  }, []);

  const settle = useCallback((err: unknown) => {
    if (isFinalOutcome(err)) current.current = null;
  }, []);

  return { keyFor, reset, settle };
}
