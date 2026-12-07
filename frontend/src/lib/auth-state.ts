/**
 * State navigasi antar halaman tamu:
 * - `from`: halaman asal sebelum diminta login, dipakai setelah login berhasil;
 * - `email` + `registered`: dari register yang login otomatisnya gagal, supaya halaman login
 *   terisi dan memberi tahu bahwa akunnya sudah dibuat.
 */
export interface AuthState {
  from?: string;
  email?: string;
  registered?: boolean;
}

// `location.state` bisa berisi apa saja (mis. dari history lama), jadi dicek per field.
export function readAuthState(state: unknown): AuthState {
  if (typeof state !== "object" || state === null) return {};
  const read: AuthState = {};
  if ("from" in state && typeof state.from === "string") read.from = state.from;
  if ("email" in state && typeof state.email === "string") {
    read.email = state.email;
  }
  if ("registered" in state && state.registered === true) {
    read.registered = true;
  }
  return read;
}
