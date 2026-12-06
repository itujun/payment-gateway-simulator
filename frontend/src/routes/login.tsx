import { useState } from "react";
import type { FormEvent } from "react";

import { Button } from "@/components/ui/button";
import { api } from "@/lib/api-client";
import { isApiError } from "@/lib/api-error";
import { startSession } from "@/lib/session";
import type { TokenResponse } from "@/lib/session";

// Form login sederhana supaya layout per role bisa dicoba di browser.
// T3.2 menggantinya dengan form lengkap (register, validasi, hitung mundur 429).
export function LoginPage() {
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setBusy(true);
    setError(null);
    try {
      const body = await api<TokenResponse>("/auth/login", {
        method: "POST",
        body: { email, password },
        auth: false,
      });
      // Tidak perlu navigate di sini: PublicOnly melihat sesi baru lalu mengalihkan.
      startSession(body);
    } catch (err) {
      setError(isApiError(err) ? err.message : "Login gagal. Coba lagi.");
      setBusy(false);
    }
  }

  return (
    <main className="flex min-h-svh items-center justify-center p-6">
      <form
        onSubmit={handleSubmit}
        className="flex w-full max-w-sm flex-col gap-4"
      >
        <h1 className="text-2xl font-semibold tracking-tight">
          Masuk ke PayWaySim
        </h1>
        <label className="flex flex-col gap-1 text-sm font-medium">
          Email
          <input
            type="email"
            name="email"
            autoComplete="email"
            required
            value={email}
            onChange={(e) => setEmail(e.target.value)}
            className="h-10 rounded-md border bg-background px-3 text-base font-normal"
          />
        </label>
        <label className="flex flex-col gap-1 text-sm font-medium">
          Password
          <input
            type="password"
            name="password"
            autoComplete="current-password"
            required
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            className="h-10 rounded-md border bg-background px-3 text-base font-normal"
          />
        </label>
        {error !== null && (
          <p role="alert" className="text-sm text-destructive">
            {error}
          </p>
        )}
        <Button type="submit" size="lg" disabled={busy}>
          {busy ? "Memproses..." : "Masuk"}
        </Button>
      </form>
    </main>
  );
}
