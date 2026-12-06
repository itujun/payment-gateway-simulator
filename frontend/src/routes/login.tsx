import { zodResolver } from "@hookform/resolvers/zod";
import { useForm } from "react-hook-form";

import { AuthCard } from "@/components/auth-card";
import { FormAlert } from "@/components/form/form-alert";
import { TextField } from "@/components/form/text-field";
import { Button } from "@/components/ui/button";
import { FieldGroup } from "@/components/ui/field";
import { useServerError } from "@/hooks/use-server-error";
import { api } from "@/lib/api-client";
import { ErrorCode, isApiError } from "@/lib/api-error";
import { loginSchema } from "@/lib/auth-schemas";
import type { LoginValues } from "@/lib/auth-schemas";
import { startSession } from "@/lib/session";
import type { TokenResponse } from "@/lib/session";

export function LoginPage() {
  const form = useForm({
    resolver: zodResolver(loginSchema),
    defaultValues: { email: "", password: "" },
  });
  // Error login tidak ditempel ke field: "email atau password salah" berlaku untuk keduanya.
  const serverError = useServerError(form);

  async function onValid(values: LoginValues) {
    // Tombol sudah dinonaktifkan, tapi form tetap bisa dikirim lewat jalan lain (mis. Enter).
    if (serverError.retryIn > 0) return;
    try {
      // `values` sudah diproses Zod: email sudah di-trim dan huruf kecil.
      const body = await api<TokenResponse>("/auth/login", {
        method: "POST",
        body: values,
        auth: false,
      });
      // Tidak perlu navigate: PublicOnly melihat sesi baru lalu mengalihkan.
      startSession(body);
    } catch (err) {
      serverError.handle(err);
      // Password salah: kosongkan supaya user mengetik ulang, bukan mengirim yang sama lagi.
      if (isApiError(err, ErrorCode.InvalidCredentials)) {
        form.resetField("password");
      }
    }
  }

  const busy = form.formState.isSubmitting;

  return (
    <AuthCard
      title="Masuk ke PayWaySim"
      description="Masuk sebagai pengguna, merchant, atau admin."
    >
      {/* noValidate: validasi dari Zod, bukan balon bawaan browser, supaya pesannya seragam. */}
      <form noValidate onSubmit={form.handleSubmit(onValid)}>
        <FieldGroup>
          <FormAlert
            message={serverError.message}
            retryIn={serverError.retryIn}
          />
          <TextField
            control={form.control}
            name="email"
            label="Email"
            type="email"
            autoComplete="email"
            inputMode="email"
            autoFocus
          />
          <TextField
            control={form.control}
            name="password"
            label="Password"
            type="password"
            autoComplete="current-password"
          />
          <Button
            type="submit"
            size="lg"
            disabled={busy || serverError.retryIn > 0}
          >
            {busy ? "Memproses..." : "Masuk"}
          </Button>
        </FieldGroup>
      </form>
    </AuthCard>
  );
}
