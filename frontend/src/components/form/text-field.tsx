import { EyeIcon, EyeOffIcon } from "lucide-react";
import { useId, useState } from "react";
import type { ComponentProps, ReactNode } from "react";
import { Controller } from "react-hook-form";
import type { Control, FieldValues, Path } from "react-hook-form";

import { Button } from "@/components/ui/button";
import {
  Field,
  FieldDescription,
  FieldError,
  FieldLabel,
} from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/utils";

// Atribut yang diatur Controller atau komponen ini sendiri tidak boleh diisi pemanggil.
type InputProps = Omit<
  ComponentProps<"input">,
  "name" | "value" | "defaultValue" | "onChange" | "onBlur" | "ref" | "id"
>;

interface TextFieldProps<T extends FieldValues> extends InputProps {
  control: Control<T>;
  name: Path<T>;
  label: string;
  description?: ReactNode;
}

/** Input + label + keterangan + pesan error dari Zod atau dari server (`setError`). */
export function TextField<T extends FieldValues>({
  control,
  name,
  label,
  description,
  type,
  className,
  ...inputProps
}: TextFieldProps<T>) {
  const id = useId();
  const descriptionId = `${id}-description`;
  const [reveal, setReveal] = useState(false);
  const isPassword = type === "password";

  return (
    <Controller
      control={control}
      name={name}
      render={({ field, fieldState }) => (
        <Field data-invalid={fieldState.invalid}>
          <FieldLabel htmlFor={id}>{label}</FieldLabel>
          <div className="relative">
            <Input
              {...inputProps}
              {...field}
              id={id}
              type={isPassword && reveal ? "text" : type}
              aria-invalid={fieldState.invalid}
              aria-describedby={
                description !== undefined ? descriptionId : undefined
              }
              className={cn(className, isPassword && "pr-10")}
            />
            {isPassword && (
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                className="absolute top-1/2 right-1 -translate-y-1/2"
                aria-label={
                  reveal ? "Sembunyikan password" : "Tampilkan password"
                }
                aria-pressed={reveal}
                onClick={() => {
                  setReveal((r) => !r);
                }}
              >
                {reveal ? <EyeOffIcon aria-hidden /> : <EyeIcon aria-hidden />}
              </Button>
            )}
          </div>
          {description !== undefined && (
            <FieldDescription id={descriptionId}>
              {description}
            </FieldDescription>
          )}
          <FieldError errors={[fieldState.error]} />
        </Field>
      )}
    />
  );
}
