import { KeyRoundIcon } from "lucide-react";
import { useEffect, useId, useState } from "react";
import type { ReactNode } from "react";

import { CopyButton } from "@/components/copy-button";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";

/**
 * API key yang baru dibuat (register merchant, rotasi di dashboard T3.7c). Server hanya menyimpan
 * hash-nya, jadi nilai asli tidak bisa ditampilkan lagi. User wajib menyatakan sudah menyimpan
 * sebelum lanjut, dan menutup/me-reload tab selama layar ini terbuka meminta konfirmasi browser.
 */
export function ApiKeyReveal({
  apiKey,
  description,
  note,
  continueLabel,
  continuing = false,
  onContinue,
}: {
  apiKey: string;
  /** Isi kotak peringatan di atas key. */
  description: ReactNode;
  /** Keterangan kecil di bawah key (opsional). */
  note?: ReactNode;
  continueLabel: string;
  continuing?: boolean;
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
        <AlertDescription>{description}</AlertDescription>
      </Alert>

      <Field>
        <FieldLabel htmlFor={keyId}>API key</FieldLabel>
        <div className="flex gap-2">
          <Input
            id={keyId}
            readOnly
            value={apiKey}
            className="font-mono text-xs"
            onFocus={(e) => {
              e.currentTarget.select();
            }}
          />
          <CopyButton value={apiKey} />
        </div>
      </Field>
      {note !== undefined && (
        <p className="text-xs text-muted-foreground">{note}</p>
      )}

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
        {continuing ? "Memproses..." : continueLabel}
      </Button>
    </FieldGroup>
  );
}
