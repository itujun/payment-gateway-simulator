import { ApiError, ErrorCode, networkError, toApiError } from "@/lib/api-error";
import {
  clearSession,
  getFreshAccessToken,
  getSession,
  refreshSession,
} from "@/lib/session";

// Semua panggilan ke backend lewat file ini. Path relatif ke /api/v1: di dev diteruskan
// proxy Vite, di production oleh Caddy, jadi selalu satu origin dan tanpa CORS.
const API_BASE = "/api/v1";

export interface RequestOptions {
  method?: "GET" | "POST" | "PATCH";
  /** Dikirim sebagai JSON. */
  body?: unknown;
  headers?: Record<string, string>;
  signal?: AbortSignal;
  /**
   * Kirim access token dan tangani 401 dengan refresh (default `true`).
   * `false` untuk route tanpa login: login, register, logout.
   */
  auth?: boolean;
}

async function send(
  path: string,
  opts: RequestOptions,
  token: string | null,
): Promise<Response> {
  const headers = new Headers(opts.headers);
  headers.set("Accept", "application/json");
  if (opts.body !== undefined) headers.set("Content-Type", "application/json");
  if (token !== null) headers.set("Authorization", `Bearer ${token}`);
  try {
    return await fetch(API_BASE + path, {
      method: opts.method ?? "GET",
      headers,
      body: opts.body === undefined ? undefined : JSON.stringify(opts.body),
      credentials: "same-origin",
      signal: opts.signal,
    });
  } catch (err) {
    // Dibatalkan pemanggil (mis. pindah halaman): diteruskan apa adanya, bukan error jaringan.
    if (opts.signal?.aborted) throw err;
    throw networkError(err);
  }
}

/**
 * Inti semua request. Respons non-2xx dilempar sebagai ApiError.
 *
 * Backend memakai satu kode `UNAUTHORIZED` untuk token kedaluwarsa maupun token rusak,
 * jadi setiap 401 pada request yang membawa token dicoba refresh lalu diulang SEKALI.
 * Mengulang aman juga untuk mutasi uang: 401 datang dari middleware `Auth`, sebelum
 * handler berjalan. Tetap 401 setelah refresh berarti sesi tidak sah: sesi dihapus.
 */
export async function request(
  path: string,
  opts: RequestOptions = {},
): Promise<Response> {
  const token = (opts.auth ?? true) ? await getFreshAccessToken() : null;

  let res = await send(path, opts, token);
  if (res.status === 401 && token !== null) {
    const latest = getSession();
    // Sesi sudah dihapus selama request berjalan (mis. logout): jangan dihidupkan lagi.
    if (latest === null) throw await toApiError(res);
    // Request lain mungkin sudah refresh selama request ini berjalan: cukup pakai tokennya.
    const retryToken =
      latest.accessToken !== token
        ? latest.accessToken
        : (await refreshSession()).accessToken;
    res = await send(path, opts, retryToken);
    if (res.status === 401) clearSession();
  }
  if (!res.ok) throw await toApiError(res);
  return res;
}

/**
 * Satu halaman daftar keyset dari backend (riwayat, daftar invoice, dst.). `next_cursor` null
 * berarti halaman terakhir; selain itu kirim sebagai query `cursor` untuk halaman berikutnya.
 */
export interface CursorPage<T> {
  data: T[];
  next_cursor: string | null;
}

/**
 * Request lalu baca body JSON sebagai `T`; 204 menghasilkan `undefined`.
 * `T` mengikuti kontrak backend (Swagger) dan tidak divalidasi saat runtime.
 */
export async function api<T>(
  path: string,
  opts: RequestOptions = {},
): Promise<T> {
  return (await apiWithHeaders<T>(path, opts)).data;
}

/**
 * Sama dengan `api`, ditambah header response. Dipakai bila header ikut menentukan tampilan,
 * mis. `Idempotent-Replayed: true` (jawaban diputar ulang dari request sebelumnya).
 */
export async function apiWithHeaders<T>(
  path: string,
  opts: RequestOptions = {},
): Promise<{ data: T; headers: Headers }> {
  const res = await request(path, opts);
  if (res.status === 204) return { data: undefined as T, headers: res.headers };
  try {
    return { data: (await res.json()) as T, headers: res.headers };
  } catch {
    throw new ApiError(
      res.status,
      ErrorCode.UnexpectedResponse,
      "Respons server bukan JSON yang valid",
    );
  }
}

/** Hasil POST ber-Idempotency-Key: `replayed` true bila backend memutar ulang jawaban lama. */
export interface IdempotentResult<T> {
  receipt: T;
  replayed: boolean;
}

/**
 * POST mutasi uang (top-up simulasi, transfer, bayar invoice, refund). Kiriman ulang dengan key
 * yang sama tidak diproses dua kali; bila backend memutar ulang jawaban request sebelumnya, header
 * `Idempotent-Replayed: true` ikut terkirim.
 */
export async function idempotentPost<T>(
  path: string,
  /** `undefined` = tanpa body (mis. bayar invoice); bentuknya harus sama setiap kirim ulang. */
  body: unknown,
  idempotencyKey: string,
): Promise<IdempotentResult<T>> {
  const { data, headers } = await apiWithHeaders<T>(path, {
    method: "POST",
    body,
    headers: { "Idempotency-Key": idempotencyKey },
  });
  return {
    receipt: data,
    replayed: headers.get("Idempotent-Replayed") === "true",
  };
}
