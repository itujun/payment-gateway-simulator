import { CheckIcon, CopyIcon, KeyRoundIcon } from "lucide-react";
import { useEffect, useId, useState } from "react";

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import type { MerchantRegistration } from "@/lib/auth-api";

/**
 * Layar setelah register merchant. Server hanya menyimpan hash API key, jadi nilai aslinya
 * tidak bisa ditampilkan lagi (yang bisa: rotasi key baru di dashboard). User wajib
 * menyatakan sudah menyimpan sebelum lanjut, dan menutup/me-reload tab selama layar ini
 * terbuka meminta konfirmasi browser.
 */
export function ApiKeyReveal({
  registration,
  continuing,
  onContinue,
}: {
  registration: MerchantRegistration;
  continuing: boolean;
  onContinue: () => void;
}) {
  const [saved, setSaved] = useState(false);
  const keyId = useId();
  const checkboxId = useId();

  useEffect(() => {
    if (saved) return;
    // preventDefault = minta browser menampilkan "Tinggalkan situs?"; teksnya diatur browser.
    const warn = (e: BeforeUnloadEvent) => {
      e.preventDefault();
    };
    window.addEventListener("beforeunload", warn);
    return () => {
      window.removeEventListener("beforeunload", warn);
    };
  }, [saved]);

  return (
    <FieldGroup>
      <Alert>
        <KeyRoundIcon aria-hidden />
        <AlertTitle>Simpan API key sekarang</AlertTitle>
        <AlertDescription>
          API key untuk <strong>{registration.merchant.business_name}</strong>{" "}
          hanya ditampilkan sekali. Pakai hanya di server (backend) kamu, jangan
          di kode frontend atau aplikasi mobile.
        </AlertDescription>
      </Alert>

      <Field>
        <FieldLabel htmlFor={keyId}>API key</FieldLabel>
        <div className="flex gap-2">
          <Input
            id={keyId}
            readOnly
            value={registration.api_key}
            className="font-mono text-xs"
            onFocus={(e) => {
              e.currentTarget.select();
            }}
          />
          <CopyButton value={registration.api_key} />
        </div>
      </Field>
      <p className="text-xs text-muted-foreground">
        Webhook secret (untuk memeriksa header <code>PayWaySim-Signature</code>)
        bisa dibuka kapan saja dari dashboard merchant.
      </p>

      <Field orientation="horizontal">
        <Checkbox
          id={checkboxId}
          checked={saved}
          onCheckedChange={(v) => {
            setSaved(v === true);
          }}
        />
        <FieldLabel htmlFor={checkboxId} className="font-normal">
          Saya sudah menyimpan API key di tempat aman
        </FieldLabel>
      </Field>

      <Button size="lg" disabled={!saved || continuing} onClick={onContinue}>
        {continuing ? "Memproses..." : "Lanjut ke dashboard"}
      </Button>
    </FieldGroup>
  );
}

type CopyState = "idle" | "copied" | "failed";

/**
 * Clipboard API hanya ada di konteks aman (HTTPS/localhost) dan bisa ditolak browser.
 * Gagal → minta salin manual; isi input sudah terpilih saat diklik.
 */
function CopyButton({ value }: { value: string }) {
  const [state, setState] = useState<CopyState>("idle");

  async function copy() {
    try {
      // Tanpa konteks aman `navigator.clipboard` tidak ada, jadi baris ini melempar TypeError
      // dan ikut ditangkap di bawah.
      await navigator.clipboard.writeText(value);
      setState("copied");
    } catch {
      setState("failed");
    }
  }

  return (
    <Button
      type="button"
      variant="outline"
      onClick={() => {
        void copy();
      }}
    >
      {state === "copied" ? (
        <CheckIcon aria-hidden />
      ) : (
        <CopyIcon aria-hidden />
      )}
      {state === "copied"
        ? "Tersalin"
        : state === "failed"
          ? "Salin manual"
          : "Salin"}
    </Button>
  );
}
