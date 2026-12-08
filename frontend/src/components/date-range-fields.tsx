import { useId } from "react";

import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { isInvalidRange } from "@/lib/datetime";

/**
 * Dua input tanggal (`YYYY-MM-DD`, hari WIB). Kedua tanggal ikut: "1 sampai 3 Desember" berarti
 * tiga hari penuh. Tanggal awal setelah tanggal akhir ditandai salah dan pesannya tampil di sini.
 */
export function DateRangeFields({
  from,
  to,
  onChange,
}: {
  from: string;
  to: string;
  onChange: (patch: { from?: string; to?: string }) => void;
}) {
  const fromId = useId();
  const toId = useId();
  const invalid = isInvalidRange(from, to);

  return (
    <div className="flex flex-col gap-2">
      <div className="flex flex-wrap gap-3">
        <Field className="w-auto" data-invalid={invalid}>
          <FieldLabel htmlFor={fromId}>Dari tanggal</FieldLabel>
          <Input
            id={fromId}
            type="date"
            value={from}
            aria-invalid={invalid}
            onChange={(e) => {
              onChange({ from: e.target.value });
            }}
          />
        </Field>
        <Field className="w-auto" data-invalid={invalid}>
          <FieldLabel htmlFor={toId}>Sampai tanggal</FieldLabel>
          <Input
            id={toId}
            type="date"
            value={to}
            aria-invalid={invalid}
            onChange={(e) => {
              onChange({ to: e.target.value });
            }}
          />
        </Field>
      </div>
      {invalid && (
        <FieldError>Tanggal awal tidak boleh setelah tanggal akhir.</FieldError>
      )}
    </div>
  );
}
