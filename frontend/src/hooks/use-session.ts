import { useSyncExternalStore } from "react";

import { getSession, subscribeSession } from "@/lib/session";
import type { Session } from "@/lib/session";

/**
 * Sesi saat ini untuk komponen React. Komponen otomatis dirender ulang setiap kali
 * sesi berubah (login, refresh, logout), karena React berlangganan lewat `subscribeSession`.
 */
export function useSession(): Session | null {
  return useSyncExternalStore(subscribeSession, getSession);
}
