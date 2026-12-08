import { zodResolver } from "@hookform/resolvers/zod";
import { useState } from "react";
import { useForm } from "react-hook-form";
import type { Control, FieldValues, Path } from "react-hook-form";
import { Link, useLocation, useNavigate, useSearchParams } from "react-router";

import { ApiKeyReveal } from "@/components/api-key-reveal";
import { AuthCard } from "@/components/auth-card";
import { FormAlert } from "@/components/form/form-alert";
import { TextField } from "@/components/form/text-field";
import { Button } from "@/components/ui/button";
import { FieldGroup } from "@/components/ui/field";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useServerError } from "@/hooks/use-server-error";
import { ErrorCode } from "@/lib/api-error";
import type { ApiError } from "@/lib/api-error";
import { logIn, registerMerchant, registerUser } from "@/lib/auth-api";
import type { Credentials, MerchantRegistration } from "@/lib/auth-api";
import {
  MAX_PASSWORD_LEN,
  MIN_PASSWORD_LEN,
  registerMerchantSchema,
  registerUserSchema,
} from "@/lib/auth-schemas";
import type {
  RegisterMerchantValues,
  RegisterUserValues,
} from "@/lib/auth-schemas";
import { readAuthState } from "@/lib/auth-state";
import type { AuthState } from "@/lib/auth-state";

type AccountKind = "user" | "merchant";

/**
 * Register lalu login otomatis (pengalihan oleh guard `PublicOnly`). Merchant melihat API key
 * dulu: login ditunda sampai user menyatakan sudah menyimpan, karena begitu sesi ada guard
 * langsung mengalihkan dan key tidak bisa ditampilkan lagi. Login otomatis gagal (mis. 429)
 * → /login dengan email terisi; akunnya tetap sudah dibuat.
 */
export function RegisterPage() {
  const [params, setParams] = useSearchParams();
  // Tab ada di URL (`?as=merchant`), jadi tautan "daftar sebagai merchant" bisa dibagikan.
  const kind: AccountKind =
    params.get("as") === "merchant" ? "merchant" : "user";
  const navigate = useNavigate();
  const { from } = readAuthState(useLocation().state);
  const [reveal, setReveal] = useState<{
    registration: MerchantRegistration;
    credentials: Credentials;
  } | null>(null);
  const [loggingIn, setLoggingIn] = useState(false);

  async function autoLogin(credentials: Credentials) {
    setLoggingIn(true);
    try {
      // Berhasil → PublicOnly mengalihkan dan halaman ini hilang; state tidak perlu diubah lagi.
      await logIn(credentials);
    } catch {
      const state: AuthState = {
        from,
        email: credentials.email,
        registered: true,
      };
      void navigate("/login", { replace: true, state });
    }
  }

  if (reveal !== null) {
    return (
      <AuthCard
        title="Akun merchant dibuat"
        description={reveal.registration.user.email}
      >
        <ApiKeyReveal
          apiKey={reveal.registration.api_key}
          description={
            <>
              API key untuk{" "}
              <strong>{reveal.registration.merchant.business_name}</strong>{" "}
              hanya ditampilkan sekali. Pakai hanya di server (backend) kamu,
              jangan di kode frontend atau aplikasi mobile.
            </>
          }
          note={
            <>
              Webhook secret (untuk memeriksa header{" "}
              <code>PayWaySim-Signature</code>) bisa dibuka kapan saja dari
              dashboard merchant.
            </>
          }
          continueLabel="Lanjut ke dashboard"
          continuing={loggingIn}
          onContinue={() => {
            void autoLogin(reveal.credentials);
          }}
        />
      </AuthCard>
    );
  }

  return (
    <AuthCard
      title="Daftar akun PayWaySim"
      description="Pengguna untuk dompet digital, merchant untuk menerima pembayaran."
      footer={
        <>
          Sudah punya akun?{" "}
          <Link
            to="/login"
            state={{ from } satisfies AuthState}
            className="font-medium text-foreground underline underline-offset-4"
          >
            Masuk
          </Link>
        </>
      }
    >
      <Tabs
        value={kind}
        onValueChange={(value) => {
          // state ikut dipertahankan: halaman asal (from) tidak hilang saat berganti tab.
          setParams(value === "merchant" ? { as: "merchant" } : {}, {
            replace: true,
            state: { from } satisfies AuthState,
          });
        }}
      >
        <TabsList className="mb-4 w-full">
          <TabsTrigger value="user">Pengguna</TabsTrigger>
          <TabsTrigger value="merchant">Merchant</TabsTrigger>
        </TabsList>
        <TabsContent value="user">
          <RegisterUserForm onRegistered={autoLogin} />
        </TabsContent>
        <TabsContent value="merchant">
          <RegisterMerchantForm
            onRegistered={(registration, credentials) => {
              setReveal({ registration, credentials });
            }}
          />
        </TabsContent>
      </Tabs>
    </AuthCard>
  );
}

// Email sudah terdaftar adalah masalah field email, bukan seluruh form.
function emailTaken(err: ApiError) {
  return err.code === ErrorCode.EmailAlreadyExists ? "email" : undefined;
}

interface AccountValues extends FieldValues {
  email: string;
  password: string;
  confirmPassword: string;
}

/** Email + password + konfirmasi, dipakai form user dan merchant. */
function AccountFields<T extends AccountValues>({
  control,
}: {
  control: Control<T>;
}) {
  return (
    <>
      <TextField
        control={control}
        name={"email" as Path<T>}
        label="Email"
        type="email"
        autoComplete="email"
        inputMode="email"
      />
      <TextField
        control={control}
        name={"password" as Path<T>}
        label="Password"
        type="password"
        autoComplete="new-password"
        description={`${MIN_PASSWORD_LEN}–${MAX_PASSWORD_LEN} karakter, berisi huruf dan angka.`}
      />
      <TextField
        control={control}
        name={"confirmPassword" as Path<T>}
        label="Konfirmasi password"
        type="password"
        autoComplete="new-password"
      />
    </>
  );
}

/** Register pengguna (wallet). Tombol tetap "Memproses..." sampai login otomatis selesai. */
function RegisterUserForm({
  onRegistered,
}: {
  onRegistered: (credentials: Credentials) => Promise<void>;
}) {
  const form = useForm({
    resolver: zodResolver(registerUserSchema),
    defaultValues: { email: "", password: "", confirmPassword: "" },
  });
  const serverError = useServerError(form, emailTaken);

  async function onValid(values: RegisterUserValues) {
    if (serverError.retryIn > 0) return;
    const credentials = { email: values.email, password: values.password };
    try {
      await registerUser(credentials);
    } catch (err) {
      serverError.handle(err);
      return;
    }
    await onRegistered(credentials);
  }

  const busy = form.formState.isSubmitting;

  return (
    <form noValidate onSubmit={form.handleSubmit(onValid)}>
      <FieldGroup>
        <FormAlert
          message={serverError.message}
          retryIn={serverError.retryIn}
        />
        <AccountFields control={form.control} />
        <Button
          type="submit"
          size="lg"
          disabled={busy || serverError.retryIn > 0}
        >
          {busy ? "Memproses..." : "Daftar"}
        </Button>
      </FieldGroup>
    </form>
  );
}

/** Register merchant. Sukses → `onRegistered` dengan API key (tampil sekali) + kredensial. */
function RegisterMerchantForm({
  onRegistered,
}: {
  onRegistered: (
    registration: MerchantRegistration,
    credentials: Credentials,
  ) => void;
}) {
  const form = useForm({
    resolver: zodResolver(registerMerchantSchema),
    defaultValues: {
      businessName: "",
      email: "",
      password: "",
      confirmPassword: "",
    },
  });
  const serverError = useServerError(form, emailTaken);

  async function onValid(values: RegisterMerchantValues) {
    if (serverError.retryIn > 0) return;
    try {
      const registration = await registerMerchant(values);
      onRegistered(registration, {
        email: values.email,
        password: values.password,
      });
    } catch (err) {
      serverError.handle(err);
    }
  }

  const busy = form.formState.isSubmitting;

  return (
    <form noValidate onSubmit={form.handleSubmit(onValid)}>
      <FieldGroup>
        <FormAlert
          message={serverError.message}
          retryIn={serverError.retryIn}
        />
        <TextField
          control={form.control}
          name="businessName"
          label="Nama bisnis"
          autoComplete="organization"
        />
        <AccountFields control={form.control} />
        <p className="text-xs text-muted-foreground">
          Callback URL untuk webhook diatur nanti dari dashboard merchant.
        </p>
        <Button
          type="submit"
          size="lg"
          disabled={busy || serverError.retryIn > 0}
        >
          {busy ? "Memproses..." : "Daftar sebagai merchant"}
        </Button>
      </FieldGroup>
    </form>
  );
}
