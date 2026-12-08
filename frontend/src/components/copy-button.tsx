import { CheckIcon, CopyIcon } from "lucide-react";
import { useState } from "react";

import { Button } from "@/components/ui/button";

type CopyState = "idle" | "copied" | "failed";

/**
 * Clipboard API hanya ada di konteks aman (HTTPS/localhost) dan bisa ditolak browser.
 * Gagal → minta salin manual (pemakai sebaiknya menampilkan nilai yang mudah dipilih).
 */
export function CopyButton({ value }: { value: string }) {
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
