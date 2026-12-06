import { isApiError, networkError, toApiError } from "@/lib/api-error";

export type Role = "user" | "merchant" | "admin";

export interface User {
  id: string;
  email: string;
  role: Role;
  created_at: string;
}

/**
 * Body login dan refresh (`loginResponse` di handler/http/auth.go). Refresh token tidak
 * ada di sini: backend menaruhnya di cookie HttpOnly yang tidak bisa dibaca JavaScript.
 */
export interface TokenResponse {
  access_token: string;
  token_type: "Bearer";
  /** Umur access token dalam detik (900 = 15 menit). */
  expires_in: number;
  user: User;
}

export interface Session {
  accessToken: string;
  /** Waktu kedaluwarsa menurut jam browser, epoch milidetik. */
  expiresAt: number;
  user: User;
}

const REFRESH_URL = "/api/v1/auth/refresh";
const LOGOUT_URL = "/api/v1/auth/logout";
const REFRESH_LOCK = "paywaysim:refresh";
/** Refresh 30 detik sebelum kedaluwarsa, supaya token tidak habis di tengah request. */
const REFRESH_EARLY_MS = 30_000;

// ---- Penyimpanan sesi ----
// Hanya di memori, tidak di localStorage: script jahat (XSS) tidak bisa mengambilnya dari
// storage. Akibatnya sesi hilang saat halaman dimuat ulang, lalu dipulihkan lewat refresh.

let current: Session | null = null;
const listeners = new Set<() => void>();

export function getSession(): Session | null {
  return current;
}

/** Berlangganan perubahan sesi (dipakai `useSyncExternalStore`). Mengembalikan fungsi berhenti. */
export function subscribeSession(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

function setSession(next: Session | null): void {
  current = next;
  for (const listener of listeners) listener();
}

/**
 * Menyimpan sesi dari body login/refresh. `expiresAt` dihitung dari `expires_in` dan jam
 * browser sendiri, jadi selisih jam browser dengan server tidak berpengaruh.
 */
export function startSession(body: TokenResponse, now = Date.now()): Session {
  const next: Session = {
    accessToken: body.access_token,
    expiresAt: now + body.expires_in * 1000,
    user: body.user,
  };
  setSession(next);
  return next;
}

export function clearSession(): void {
  if (current !== null) setSession(null);
}

// ---- Refresh ----

let inflight: Promise<Session> | null = null;

/**
 * Menukar refresh token (cookie) dengan access token baru. Backend menganggap satu
 * refresh token yang dipakai dua kali sebagai pencurian dan mencabut semua sesi akun itu,
 * jadi refresh wajib satu per satu:
 *   - dalam satu tab, semua pemanggil menunggu promise yang sama (single-flight);
 *   - antar tab, Web Locks membuat tab berikutnya menunggu, lalu mengirim cookie baru
 *     hasil rotasi tab sebelumnya.
 *
 * Gagal 401/403 (sesi habis, dicabut, atau akun nonaktif): sesi dihapus.
 * Gagal sementara (jaringan, 429, 5xx): sesi dibiarkan dan error dilempar.
 */
export function refreshSession(): Promise<Session> {
  inflight ??= withRefreshLock(doRefresh).finally(() => {
    inflight = null;
  });
  return inflight;
}

function withRefreshLock<T>(fn: () => Promise<T>): Promise<T> {
  // navigator.locks hanya ada di konteks aman (HTTPS atau localhost).
  if (typeof navigator === "undefined" || !("locks" in navigator)) return fn();
  return navigator.locks.request(REFRESH_LOCK, fn);
}

async function doRefresh(): Promise<Session> {
  let res: Response;
  try {
    // Cookie refresh_token ikut terkirim otomatis (origin sama, Path=/api/v1/auth).
    res = await fetch(REFRESH_URL, {
      method: "POST",
      credentials: "same-origin",
    });
  } catch (err) {
    throw networkError(err);
  }
  if (!res.ok) {
    const err = await toApiError(res);
    if (err.status === 401 || err.status === 403) clearSession();
    throw err;
  }
  return startSession((await res.json()) as TokenResponse);
}

/**
 * Access token untuk request berikutnya, di-refresh dulu bila hampir kedaluwarsa.
 * `null` berarti belum login. Bila refresh gagal sementara tetapi token lama belum
 * benar-benar habis, token lama tetap dipakai.
 */
export async function getFreshAccessToken(
  now = Date.now(),
): Promise<string | null> {
  const session = current;
  if (session === null) return null;
  if (session.expiresAt - now > REFRESH_EARLY_MS) return session.accessToken;
  try {
    return (await refreshSession()).accessToken;
  } catch (err) {
    const sessionEnded =
      isApiError(err) && (err.status === 401 || err.status === 403);
    if (!sessionEnded && session.expiresAt > now) return session.accessToken;
    throw err;
  }
}

// ---- Logout ----

/**
 * Mencabut refresh token di server, lalu menghapus sesi di memori.
 *
 * Memakai kunci yang sama dengan refresh: refresh yang berjalan bersamaan dengan logout
 * bisa mengirim cookie yang baru saja dicabut, dan backend menganggapnya pencurian
 * (semua sesi akun itu ikut dicabut). Refresh yang sedang berjalan di tab ini ditunggu
 * dulu, karena tanpa Web Locks hanya `inflight` yang tahu ada refresh.
 *
 * Gagal (jaringan, 429, 5xx): sesi dibiarkan dan error dilempar. Cookie mungkin masih sah,
 * jadi menghapus sesi saja membuat user mengira sudah keluar padahal reload memulihkannya.
 */
export async function logOut(): Promise<void> {
  await inflight?.catch(() => undefined);
  await withRefreshLock(async () => {
    let res: Response;
    try {
      res = await fetch(LOGOUT_URL, {
        method: "POST",
        credentials: "same-origin",
      });
    } catch (err) {
      throw networkError(err);
    }
    if (!res.ok) throw await toApiError(res);
  });
  clearSession();
}
