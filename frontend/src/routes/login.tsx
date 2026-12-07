import { zodResolver } from "@hookform/resolvers/zod";
import { CircleCheckIcon } from "lucide-react";
import { useForm } from "react-hook-form";
import { Link, useLocation } from "react-router";

import { AuthCard } from "@/components/auth-card";
import { FormAlert } from "@/components/form/form-alert";
import { TextField } from "@/components/form/text-field";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { FieldGroup } from "@/components/ui/field";
import { useServerError } from "@/hooks/use-server-error";
import { ErrorCode, isApiError } from "@/lib/api-error";
import { logIn } from "@/lib/auth-api";
import { loginSchema } from "@/lib/auth-schemas";
import type { LoginValues } from "@/lib/auth-schemas";
import { readAuthState } from "@/lib/auth-state";
import type { AuthState } from "@/lib/auth-state";

export function LoginPage() {
  // Dari register yang login otomatisnya gagal: email terisi + kabar akun sudah dibuat.
  const { from, email, registered } = readAuthState(useLocation().state);
  const form = useForm({
    resolver: zodResolver(loginSchema),
    defaultValues: { email: email ?? "", password: "" },
  });
  // Error login tidak ditempel ke field: "email atau password salah" berlaku untuk keduanya.
  const serverError = useServerError(form);

  async function onValid(values: LoginValues) {
    // Tombol sudah dinonaktifkan, tapi form tetap bisa dikirim lewat jalan lain (mis. Enter).
    if (serverError.retryIn > 0) return;
    try {
      // `values` sudah diproses Zod: email sudah di-trim dan huruf kecil.
      await logIn(values);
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
      footer={
        <>
          Belum punya akun?{" "}
          <Link
            to="/register"
            // Halaman asal ikut dibawa, supaya setelah daftar tetap kembali ke sana.
            state={{ from } satisfies AuthState}
            className="font-medium text-foreground underline underline-offset-4"
          >
            Daftar
          </Link>
        </>
      }
    >
      {/* noValidate: validasi dari Zod, bukan balon bawaan browser, supaya pesannya seragam. */}
      <form noValidate onSubmit={form.handleSubmit(onValid)}>
        <FieldGroup>
          {registered === true && serverError.message === undefined && (
            <Alert>
              <CircleCheckIcon aria-hidden />
              <AlertDescription>
                Akun berhasil dibuat. Silakan masuk.
              </AlertDescription>
            </Alert>
          )}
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
            autoFocus={email === undefined}
          />
          <TextField
            control={form.control}
            name="password"
            label="Password"
            type="password"
            autoComplete="current-password"
            autoFocus={email !== undefined}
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
