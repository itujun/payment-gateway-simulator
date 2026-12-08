import { QueryClient } from "@tanstack/react-query";

import { isApiError } from "@/lib/api-error";
import type { ApiError } from "@/lib/api-error";
import { getSession, subscribeSession } from "@/lib/session";

/** Percobaan ulang otomatis paling banyak untuk satu query yang gagal sementara. */
const MAX_QUERY_RETRIES = 2;
/** `Retry-After` lebih lama dari ini tidak ditunggu diam-diam; user yang memilih "Coba lagi". */
const MAX_AUTO_RETRY_AFTER_S = 10;

/**
 * Gagal sementara: tanpa respons (jaringan), 429, 502, 503. Mengulang bisa berhasil.
 * 4xx lain (403 akun nonaktif, 404, 422) akan tetap sama, jadi tidak diulang.
 */
export function isTransientError(err: unknown): err is ApiError {
  return isApiError(err) && [0, 429, 502, 503].includes(err.status);
}

export function createQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: {
      queries: {
        retry: (failureCount, err) =>
          failureCount < MAX_QUERY_RETRIES &&
          isTransientError(err) &&
          (err.retryAfter ?? 0) <= MAX_AUTO_RETRY_AFTER_S,
        // Ikuti Retry-After dari server bila ada; selain itu jeda 2, 4, ... maks. 8 detik.
        retryDelay: (attempt, err) =>
          isApiError(err) && err.retryAfter !== null
            ? err.retryAfter * 1000
            : Math.min(1000 * 2 ** (attempt + 1), 8000),
      },
      // Mutasi tidak pernah diulang otomatis: retry kiriman uang harus sadar Idempotency-Key.
      mutations: { retry: false },
    },
  });
}

/**
 * Data milik user lama tidak boleh terlihat oleh user berikutnya di tab yang sama: seluruh
 * cache dibuang setiap kali sesi berakhir (logout, refresh ditolak) atau berganti user.
 * Refresh token biasa (user sama) tidak membuang apa pun. Mengembalikan fungsi berhenti.
 */
export function bindSessionToCache(queryClient: QueryClient): () => void {
  let userId = getSession()?.user.id ?? null;
  return subscribeSession(() => {
    const next = getSession()?.user.id ?? null;
    if (next === userId) return;
    userId = next;
    queryClient.clear();
  });
}
