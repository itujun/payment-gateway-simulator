import { api } from "@/lib/api-client";
import { startSession } from "@/lib/session";
import type { Session, TokenResponse, User } from "@/lib/session";

// Panggilan auth untuk tamu (belum punya access token), jadi semuanya `auth: false`.

export interface Credentials {
  email: string;
  password: string;
}

/** Cermin `registerMerchantResponse` backend. `api_key` hanya ada di sini, sekali. */
export interface MerchantRegistration {
  user: User;
  merchant: {
    id: string;
    business_name: string;
    api_key_prefix: string;
    created_at: string;
  };
  api_key: string;
}

/**
 * Login lalu mulai sesi. Dipakai halaman login dan login otomatis setelah register.
 * Tidak perlu navigate: guard `PublicOnly` melihat sesi baru lalu mengalihkan.
 */
export async function logIn(credentials: Credentials): Promise<Session> {
  const body = await api<TokenResponse>("/auth/login", {
    method: "POST",
    body: credentials,
    auth: false,
  });
  return startSession(body);
}

export function registerUser(credentials: Credentials): Promise<User> {
  return api<User>("/auth/register", {
    method: "POST",
    body: credentials,
    auth: false,
  });
}

export function registerMerchant(
  input: Credentials & { businessName: string },
): Promise<MerchantRegistration> {
  return api<MerchantRegistration>("/auth/register/merchant", {
    method: "POST",
    // Nama field backend snake_case; konfirmasi password tidak pernah dikirim.
    body: {
      email: input.email,
      password: input.password,
      business_name: input.businessName,
    },
    auth: false,
  });
}
